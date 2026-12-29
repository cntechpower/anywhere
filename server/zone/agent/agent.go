package agent

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hashicorp/yamux"

	"github.com/cntechpower/anywhere/conn"
	"github.com/cntechpower/anywhere/constants"
	"github.com/cntechpower/anywhere/internal/log"
	"github.com/cntechpower/anywhere/internal/metrics"
	"github.com/cntechpower/anywhere/model"
)

// healthyTimeout is how long an agent may stay silent (no heartbeat) before it
// is considered unhealthy. Agents send a heartbeat every second.
const healthyTimeout = 30 * time.Second

// ErrNoMuxSession indicates the agent has no active yamux transport sessions
// (for example, a legacy agent or an agent still establishing mux connections).
var ErrNoMuxSession = errors.New("no active mux session")

type IAgent interface {
	ResetAdminConn(c net.Conn)
	AddMuxSession(c net.Conn) error
	OpenTCPStream(localAddr string) (net.Conn, error)
	OpenTCPStreamWithOptions(localAddr string, compress bool) (net.Conn, error)
	AskProxyConn(proxyAddr string) error
	ConsumeProxyToken(proxyAddr, token string) bool
	Info() *model.AgentInfoInServer
	IsHealthy() bool
	LastAckRcvTime() time.Time
	LastRTT() time.Duration
	SendUDPData(sessionID uint32, localAddr string, data []byte) error
	SendP2PPunchReq(msg *model.P2PPunchReqMsg) error
	Close()
}

// Agent represents one connected agent on the server side.
//
// The admin connection may be replaced (agent reconnects) while readers of the
// old connection are still blocked in Receive. Each connection generation has
// its own context; replacing the connection cancels the previous reader so
// exactly one goroutine consumes messages at a time.
type Agent struct {
	zone       string
	id         string
	userName   string
	remoteAddr string

	mu        sync.Mutex
	adminConn *conn.WrappedConn
	cancel    context.CancelFunc

	muxMu       sync.Mutex
	muxSessions []*yamux.Session
	muxNext     atomic.Uint64

	udpStreamMu sync.Mutex
	udpStream   *yamux.Stream
	udpWriteMu  sync.Mutex

	tokenMu sync.Mutex
	// tokens maps proxyAddr -> token -> expiry. Tokens are single use and bind
	// a data connection to this authenticated control connection.
	tokens map[string]map[string]time.Time

	onUDPResp func(*model.UDPDataMsg)

	lastAckRcv  atomic.Int64 // unix nano
	lastAckSend atomic.Int64 // unix nano
	lastRTTNs   atomic.Int64 // nanoseconds
}

func NewAgentInfo(userName, zoneName, agentId string, c net.Conn, onUDPResp func(*model.UDPDataMsg)) *Agent {
	a := &Agent{
		zone:       zoneName,
		id:         agentId,
		userName:   userName,
		remoteAddr: c.RemoteAddr().String(),
		tokens:     make(map[string]map[string]time.Time),
		onUDPResp:  onUDPResp,
	}
	a.lastAckRcv.Store(time.Now().UnixNano())
	metrics.AgentOnline.WithLabelValues(a.userName, a.zone, a.id).Set(1)
	a.setAdminConn(c)
	return a
}

func (a *Agent) setAdminConn(c net.Conn) {
	a.mu.Lock()
	if c != nil && c.RemoteAddr() != nil {
		a.remoteAddr = c.RemoteAddr().String()
	}
	if a.cancel != nil {
		a.cancel()
	}
	if a.adminConn == nil {
		a.adminConn = conn.NewWrappedConn(a.id, c)
	} else {
		a.adminConn.ResetConn(c)
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.mu.Unlock()
	a.lastAckRcv.Store(time.Now().UnixNano())
	go a.run(ctx)
}

func (a *Agent) ResetAdminConn(c net.Conn) {
	metrics.AgentReconnectsTotal.WithLabelValues(a.userName, a.zone, a.id).Inc()
	metrics.AgentOnline.WithLabelValues(a.userName, a.zone, a.id).Set(1)
	a.setAdminConn(c)
}

func (a *Agent) run(ctx context.Context) {
	h := log.NewHeader("agentAdminConn")
	msg := &model.RequestMsg{}
	for {
		if ctx.Err() != nil {
			return
		}
		if err := a.adminConn.Receive(msg); err != nil {
			if ctx.Err() != nil {
				return
			}
			h.Infof("agent %s admin conn closed: %v, waiting for reconnect", a.id, err)
			_ = a.adminConn.Close()
			return
		}
		switch msg.ReqType {
		case model.PkgReqHeartBeatPing:
			hb, err := model.ParseHeartBeatPkg(msg.Message)
			if err != nil {
				h.Errorf("agent %s sent a corrupted heartbeat: %v", a.id, err)
				_ = a.adminConn.Close()
				return
			}
			if hb.LastRTTMicros > 0 {
				rtt := time.Duration(hb.LastRTTMicros) * time.Microsecond
				a.lastRTTNs.Store(int64(rtt))
				metrics.AgentHeartbeatRTT.WithLabelValues(a.userName, a.zone, a.id).Observe(rtt.Seconds())
			}
			if err := a.adminConn.Send(model.NewHeartBeatPongMsg(
				a.adminConn.GetLocalAddr(), a.adminConn.GetRemoteAddr(), a.zone, a.id)); err != nil {
				h.Errorf("send heartbeat pong to agent %s error: %v", a.id, err)
				_ = a.adminConn.Close()
				return
			}
			now := time.Now().UnixNano()
			prev := a.lastAckRcv.Load()
			if prev > 0 && now >= prev {
				metrics.AgentHeartbeatInterval.WithLabelValues(a.userName, a.zone, a.id).Observe(time.Duration(now - prev).Seconds())
			}
			a.lastAckSend.Store(now)
			a.lastAckRcv.Store(now)
		case model.PkgUDPDataResp:
			m, err := model.ParseUDPDataMsg(msg.Message)
			if err != nil {
				h.Errorf("agent %s sent a corrupted udp response: %v", a.id, err)
				continue
			}
			if a.onUDPResp != nil {
				a.onUDPResp(m)
			}
		default:
			h.Errorf("agent %s sent unknown message type %s, closing admin conn", a.id, msg.ReqType)
			_ = a.adminConn.Close()
			return
		}
	}
}

func (a *Agent) AskProxyConn(proxyAddr string) error {
	token, err := newToken()
	if err != nil {
		return err
	}
	a.storeToken(proxyAddr, token)
	if err := a.adminConn.Send(model.NewTunnelBeginMsg(a.userName, a.zone, a.id, proxyAddr, token)); err != nil {
		a.dropToken(proxyAddr, token)
		return fmt.Errorf("agent %s request for new proxy conn error: %w", a.id, err)
	}
	return nil
}

func (a *Agent) storeToken(proxyAddr, token string) {
	now := time.Now()
	a.tokenMu.Lock()
	defer a.tokenMu.Unlock()
	// Prune expired tokens so failed local dials never leak memory.
	for addr, tokens := range a.tokens {
		for tok, exp := range tokens {
			if !exp.After(now) {
				delete(tokens, tok)
			}
		}
		if len(tokens) == 0 {
			delete(a.tokens, addr)
		}
	}
	m, ok := a.tokens[proxyAddr]
	if !ok {
		m = make(map[string]time.Time)
		a.tokens[proxyAddr] = m
	}
	m[token] = now.Add(constants.ProxyTokenTTLSeconds * time.Second)
}

func (a *Agent) dropToken(proxyAddr, token string) {
	a.tokenMu.Lock()
	defer a.tokenMu.Unlock()
	if m, ok := a.tokens[proxyAddr]; ok {
		delete(m, token)
		if len(m) == 0 {
			delete(a.tokens, proxyAddr)
		}
	}
}

// ConsumeProxyToken validates and burns a one time token.
func (a *Agent) ConsumeProxyToken(proxyAddr, token string) bool {
	if token == "" {
		return false
	}
	a.tokenMu.Lock()
	defer a.tokenMu.Unlock()
	now := time.Now()
	m, ok := a.tokens[proxyAddr]
	if !ok {
		return false
	}
	expiry, ok := m[token]
	if !ok {
		return false
	}
	delete(m, token)
	if len(m) == 0 {
		delete(a.tokens, proxyAddr)
	}
	return expiry.After(now)
}

func (a *Agent) Info() *model.AgentInfoInServer {
	a.mu.Lock()
	remoteAddr := a.remoteAddr
	a.mu.Unlock()
	a.muxMu.Lock()
	muxCount := len(a.muxSessions)
	a.muxMu.Unlock()
	return &model.AgentInfoInServer{
		UserName:    a.userName,
		ZoneName:    a.zone,
		Id:          a.id,
		RemoteAddr:  remoteAddr,
		LastAckRcv:  a.LastAckRcvTime(),
		LastAckSend: time.Unix(0, a.lastAckSend.Load()),
		LastRTTMs:   time.Duration(a.lastRTTNs.Load()).Milliseconds(),
		MuxSessions: muxCount,
	}
}

func (a *Agent) IsHealthy() bool {
	if !a.adminConn.IsValid() {
		return false
	}
	return time.Since(a.LastAckRcvTime()) < healthyTimeout
}

func (a *Agent) LastAckRcvTime() time.Time {
	return time.Unix(0, a.lastAckRcv.Load())
}

func (a *Agent) LastRTT() time.Duration {
	return time.Duration(a.lastRTTNs.Load())
}

func (a *Agent) SendUDPData(sessionID uint32, localAddr string, data []byte) error {
	if a.hasMuxSession() {
		if err := a.sendBinaryUDP(sessionID, localAddr, data); err == nil {
			return nil
		}
		// Retry once on a fresh binary UDP stream if the previous one died.
		if a.hasMuxSession() {
			if err := a.sendBinaryUDP(sessionID, localAddr, data); err == nil {
				return nil
			}
		}
	}
	return a.adminConn.Send(model.NewUDPDataMsg(sessionID, localAddr, data))
}

func (a *Agent) SendP2PPunchReq(msg *model.P2PPunchReqMsg) error {
	return a.adminConn.Send(model.NewP2PPunchReqMsg(msg))
}

// AddMuxSession attaches a new yamux transport connection opened by the agent.
func (a *Agent) AddMuxSession(c net.Conn) error {
	sess, err := yamux.Client(c, conn.DefaultMuxConfig())
	if err != nil {
		return fmt.Errorf("init yamux client for agent %s: %w", a.id, err)
	}
	a.muxMu.Lock()
	// Prune dead sessions before appending.
	live := a.muxSessions[:0]
	for _, s := range a.muxSessions {
		if !s.IsClosed() {
			live = append(live, s)
		}
	}
	a.muxSessions = append(live, sess)
	count := len(a.muxSessions)
	a.muxMu.Unlock()
	metrics.AgentMuxSessions.WithLabelValues(a.userName, a.zone, a.id).Set(float64(count))
	return nil
}

func (a *Agent) hasMuxSession() bool {
	a.muxMu.Lock()
	defer a.muxMu.Unlock()
	for _, s := range a.muxSessions {
		if !s.IsClosed() {
			return true
		}
	}
	return false
}

func (a *Agent) pickMuxSession() *yamux.Session {
	a.muxMu.Lock()
	defer a.muxMu.Unlock()
	live := a.muxSessions[:0]
	for _, s := range a.muxSessions {
		if !s.IsClosed() {
			live = append(live, s)
		}
	}
	a.muxSessions = live
	metrics.AgentMuxSessions.WithLabelValues(a.userName, a.zone, a.id).Set(float64(len(live)))
	if len(live) == 0 {
		return nil
	}
	idx := a.muxNext.Add(1) - 1
	return live[idx%uint64(len(live))]
}

// OpenTCPStream opens a multiplexed TCP tunnel stream directly to localAddr
// without a control-plane round trip or a fresh TCP/TLS handshake.
func (a *Agent) OpenTCPStream(localAddr string) (net.Conn, error) {
	return a.OpenTCPStreamWithOptions(localAddr, false)
}

func (a *Agent) OpenTCPStreamWithOptions(localAddr string, compress bool) (net.Conn, error) {
	for attempt := 0; attempt < 2; attempt++ {
		sess := a.pickMuxSession()
		if sess == nil {
			return nil, ErrNoMuxSession
		}
		stream, err := sess.OpenStream()
		if err != nil {
			_ = sess.Close()
			continue
		}
		if compress {
			err = conn.WriteTCPCompressedStreamHeader(stream, localAddr)
		} else {
			err = conn.WriteTCPStreamHeader(stream, localAddr)
		}
		if err != nil {
			_ = stream.Close()
			continue
		}
		var c net.Conn = conn.WrapMuxStream(stream)
		if compress {
			c = conn.NewCompressedConn(c)
		}
		return c, nil
	}
	return nil, ErrNoMuxSession
}

func (a *Agent) ensureUDPStream() (*yamux.Stream, error) {
	a.udpStreamMu.Lock()
	defer a.udpStreamMu.Unlock()
	if a.udpStream != nil && !a.udpStream.Session().IsClosed() {
		return a.udpStream, nil
	}
	sess := a.pickMuxSession()
	if sess == nil {
		return nil, ErrNoMuxSession
	}
	stream, err := sess.OpenStream()
	if err != nil {
		return nil, err
	}
	if err := conn.WriteUDPStreamHeader(stream); err != nil {
		_ = stream.Close()
		return nil, err
	}
	a.udpStream = stream
	go a.readBinaryUDPStream(stream)
	return stream, nil
}

func (a *Agent) dropUDPStream(stream *yamux.Stream) {
	a.udpStreamMu.Lock()
	if a.udpStream == stream {
		a.udpStream = nil
	}
	a.udpStreamMu.Unlock()
	if stream != nil {
		_ = stream.SetDeadline(time.Now())
		_ = stream.Close()
	}
}

func (a *Agent) sendBinaryUDP(sessionID uint32, localAddr string, data []byte) error {
	stream, err := a.ensureUDPStream()
	if err != nil {
		return err
	}
	a.udpWriteMu.Lock()
	err = conn.WriteBinaryUDP(stream, sessionID, localAddr, data)
	a.udpWriteMu.Unlock()
	if err != nil {
		a.dropUDPStream(stream)
		return err
	}
	return nil
}

func (a *Agent) readBinaryUDPStream(stream *yamux.Stream) {
	defer a.dropUDPStream(stream)
	reader := bufio.NewReaderSize(stream, 64<<10)
	buf := make([]byte, constants.UDPMaxDatagramSize)
	for {
		sessionID, localAddr, payload, err := conn.ReadBinaryUDP(reader, buf)
		if err != nil {
			return
		}
		if a.onUDPResp != nil {
			a.onUDPResp(&model.UDPDataMsg{
				SessionID: sessionID,
				LocalAddr: localAddr,
				Data:      payload,
			})
		}
	}
}

func (a *Agent) Close() {
	a.mu.Lock()
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
	}
	if a.adminConn != nil {
		_ = a.adminConn.Close()
	}
	a.mu.Unlock()

	a.udpStreamMu.Lock()
	us := a.udpStream
	a.udpStream = nil
	a.udpStreamMu.Unlock()
	if us != nil {
		_ = us.SetDeadline(time.Now())
		_ = us.Close()
	}

	a.muxMu.Lock()
	sessions := a.muxSessions
	a.muxSessions = nil
	a.muxMu.Unlock()
	metrics.AgentMuxSessions.WithLabelValues(a.userName, a.zone, a.id).Set(0)
	metrics.AgentOnline.WithLabelValues(a.userName, a.zone, a.id).Set(0)
	for _, s := range sessions {
		_ = s.Close()
	}
}

func newToken() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
