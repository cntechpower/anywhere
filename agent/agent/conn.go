package agent

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/hashicorp/yamux"

	"github.com/cntechpower/anywhere/conn"
	"github.com/cntechpower/anywhere/constants"
	"github.com/cntechpower/anywhere/internal/log"
	"github.com/cntechpower/anywhere/internal/metrics"
	"github.com/cntechpower/anywhere/model"
	"github.com/cntechpower/anywhere/util"
)

const (
	dialTimeout       = 5 * time.Second
	handshakeTimeout  = 5 * time.Second
	heartbeatInterval = time.Second
	heartbeatTimeout  = 30 * time.Second
	tunnelDialTimeout = 10 * time.Second
)

func (a *Agent) setStatus(status string) {
	a.statusMu.Lock()
	a.status = status
	a.statusMu.Unlock()
}

// sleep waits for d or until the agent stops. It returns false when stopped.
func (a *Agent) sleep(d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-a.ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// controlLoop keeps exactly one control connection alive. Reconnection is
// handled here only, so there can never be two goroutines competing for the
// same admin connection.
func (a *Agent) controlLoop() {
	defer a.wg.Done()
	h := log.NewHeader("agentControlLoop")
	wait := reconnectMinWait
	for {
		if a.ctx.Err() != nil {
			return
		}
		if err := a.connectOnce(); err != nil {
			a.setStatus(statusReconnect)
			h.Errorf("connect to server %s failed: %v, retry in %v", a.serverAddr, err, wait)
			if !a.sleep(wait) {
				return
			}
			wait *= 2
			if wait > reconnectMaxWait {
				wait = reconnectMaxWait
			}
			continue
		}
		wait = reconnectMinWait
		a.runControlConn()
		if a.ctx.Err() != nil {
			return
		}
		h.Infof("control connection to %s lost, reconnecting", a.serverAddr)
		a.setStatus(statusReconnect)
		if !a.sleep(reconnectMinWait) {
			return
		}
	}
}

func (a *Agent) connectOnce() error {
	c, err := a.dialServer()
	if err != nil {
		return err
	}
	a.adminConn.ResetConn(c)
	a.setStatus(statusInit)
	if err := a.adminConn.Send(model.NewAgentRegisterMsg(a.zone, a.id, a.user, a.password)); err != nil {
		_ = c.Close()
		return fmt.Errorf("send register pkg: %w", err)
	}
	now := time.Now().UnixNano()
	a.lastAckSend.Store(now)
	a.lastAckRcv.Store(now)
	a.setStatus(statusRunning)
	log.Infof(log.NewHeader("agent"), "control connection to %s established", a.serverAddr)
	return nil
}

func (a *Agent) dialServer() (*tls.Conn, error) {
	dialer := net.Dialer{
		Timeout:   dialTimeout,
		KeepAlive: 30 * time.Second,
		Control:   util.SocketBufferControl(util.DefaultTCPSocketBufferSize),
	}
	raw, err := dialer.DialContext(a.ctx, "tcp", a.serverAddr)
	if err != nil {
		return nil, err
	}
	tlsConn := tls.Client(raw, a.credential)
	ctx, cancel := context.WithTimeout(a.ctx, handshakeTimeout)
	defer cancel()
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		_ = raw.Close()
		return nil, fmt.Errorf("tls handshake: %w", err)
	}
	return tlsConn, nil
}

func (a *Agent) runControlConn() {
	connCtx, cancel := context.WithCancel(a.ctx)
	defer cancel()

	var hb sync.WaitGroup
	hb.Add(1)
	go func() {
		defer hb.Done()
		a.heartbeatLoop(connCtx)
	}()
	for i := 0; i < a.muxConns; i++ {
		hb.Add(1)
		go func(idx int) {
			defer hb.Done()
			a.muxLoop(connCtx, idx)
		}(i)
	}

	h := log.NewHeader("agentControlConn")
	msg := &model.RequestMsg{}
loop:
	for {
		if connCtx.Err() != nil {
			break
		}
		if err := a.adminConn.Receive(msg); err != nil {
			if connCtx.Err() == nil {
				h.Infof("receive from admin conn error: %v", err)
			}
			break
		}
		switch msg.ReqType {
		case model.PkgTunnelBegin:
			m, err := model.ParseTunnelBeginPkg(msg.Message)
			if err != nil {
				h.Errorf("corrupted tunnel begin pkg: %v", err)
				continue
			}
			go a.newProxyConn(m.LocalAddr, m.Token)
		case model.PkgReqHeartBeatPong:
			now := time.Now().UnixNano()
			a.lastAckRcv.Store(now)
			if sent := a.lastAckSend.Load(); sent > 0 && now >= sent {
				rtt := time.Duration(now - sent)
				a.lastRTTMicros.Store(rtt.Microseconds())
				metrics.AgentHeartbeatRTT.WithLabelValues(a.user, a.zone, a.id).Observe(rtt.Seconds())
			}
		case model.PkgAuthenticationFail:
			m, _ := model.ParseAuthenticationFailMsg(msg.Message)
			h.Errorf("authentication failed: %s, stopping agent", m.ErrorMsg)
			a.setStatus(statusStopped)
			cancel()
			a.cancel()
			break loop
		case model.PkgUDPData:
			m, err := model.ParseUDPDataMsg(msg.Message)
			if err != nil {
				h.Errorf("corrupted udp data pkg: %v", err)
				continue
			}
			a.udp.Handle(m)
		case model.PkgP2PPunchReq:
			m, err := model.ParseP2PPunchReqMsg(msg.Message)
			if err != nil {
				h.Warn("corrupted p2p punch req", "error", err)
				continue
			}
			go a.handleP2PPunchReq(m)
		default:
			h.Errorf("unknown message type %s", msg.ReqType)
		}
	}

	cancel()
	_ = a.adminConn.Close()
	hb.Wait()
}

func (a *Agent) heartbeatLoop(ctx context.Context) {
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if time.Since(time.Unix(0, a.lastAckRcv.Load())) > heartbeatTimeout {
				log.Infof(log.NewHeader("agentHeartbeat"), "heartbeat pong timeout after %v, closing admin conn", heartbeatTimeout)
				_ = a.adminConn.Close()
				return
			}
			if err := a.adminConn.Send(model.NewHeartBeatPingMsgWithRTT(
				a.adminConn.GetLocalAddr(), a.adminConn.GetRemoteAddr(), a.zone, a.id, a.lastRTTMicros.Load())); err != nil {
				log.Infof(log.NewHeader("agentHeartbeat"), "send heartbeat error: %v", err)
				// Closing unblocks the reader, which triggers a reconnect.
				_ = a.adminConn.Close()
				return
			}
			a.lastAckSend.Store(time.Now().UnixNano())
		}
	}
}

// newProxyConn opens the local service connection and attaches it to the
// server side connection pool. Local and server dials run concurrently to
// cut tunnel setup latency in half.
func (a *Agent) newProxyConn(localAddr, token string) {
	h := log.NewHeader("agentNewProxyConn")

	type localRes struct {
		c   net.Conn
		err error
	}
	localCh := make(chan localRes, 1)
	go func() {
		d := net.Dialer{
			Timeout: tunnelDialTimeout,
			Control: util.SocketBufferControl(util.DefaultTCPSocketBufferSize),
		}
		c, err := d.DialContext(a.ctx, "tcp", localAddr)
		localCh <- localRes{c: c, err: err}
	}()

	c, serverErr := a.dialServer()
	lr := <-localCh
	if lr.err != nil {
		h.Errorf("dial localAddr %s error: %v", localAddr, lr.err)
		if c != nil {
			_ = c.Close()
		}
		return
	}
	if serverErr != nil {
		h.Errorf("dial server for tunnel error: %v", serverErr)
		_ = lr.c.Close()
		return
	}
	dst := lr.c
	wc := conn.NewWrappedConn("server", c)
	if err := wc.Send(model.NewTunnelBeginMsg(a.user, a.zone, a.id, localAddr, token)); err != nil {
		h.Errorf("send tunnel begin pkg error: %v", err)
		_ = wc.Close()
		_ = dst.Close()
		return
	}

	idx := a.joinedConn.Add(context.Background(), wc, conn.NewWrappedConn(localAddr, dst))
	conn.JoinConn(wc.GetConn(), dst)
	if err := a.joinedConn.Remove(idx); err != nil {
		h.Infof("remove joined conn %d: %v", idx, err)
	}
}

// muxLoop maintains one persistent yamux transport connection to the server
// while the control connection context is alive.
func (a *Agent) muxLoop(ctx context.Context, idx int) {
	h := log.NewHeader(fmt.Sprintf("agentMux-%d", idx))
	wait := 100 * time.Millisecond
	for {
		if ctx.Err() != nil {
			return
		}
		start := time.Now()
		if err := a.runMuxSessionOnce(ctx); err != nil && ctx.Err() == nil {
			h.Infof("mux session ended: %v, retry in %v", err, wait)
		}
		if ctx.Err() != nil {
			return
		}
		if time.Since(start) > 5*time.Second {
			wait = reconnectMinWait
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		if wait < reconnectMinWait {
			wait = reconnectMinWait
		} else {
			wait *= 2
			if wait > reconnectMaxWait {
				wait = reconnectMaxWait
			}
		}
	}
}

func (a *Agent) runMuxSessionOnce(ctx context.Context) error {
	c, err := a.dialServer()
	if err != nil {
		return err
	}
	wc := conn.NewWrappedConn("server", c)
	if err := wc.Send(model.NewMuxRegisterMsg(a.zone, a.id, a.user, a.password)); err != nil {
		_ = c.Close()
		return fmt.Errorf("send mux register pkg: %w", err)
	}
	sess, err := yamux.Server(c, conn.DefaultMuxConfig())
	if err != nil {
		_ = c.Close()
		return fmt.Errorf("init yamux server: %w", err)
	}
	a.activeMuxSessions.Add(1)
	defer a.activeMuxSessions.Add(-1)

	sessDone := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = sess.Close()
		case <-sessDone:
		}
	}()
	defer func() {
		close(sessDone)
		_ = sess.Close()
	}()

	for {
		stream, err := sess.AcceptStream()
		if err != nil {
			return err
		}
		go a.handleMuxStream(stream)
	}
}

func (a *Agent) handleMuxStream(stream *yamux.Stream) {
	h := log.NewHeader("agentMuxStream")
	streamType, localAddr, err := conn.ReadStreamHeader(stream)
	if err != nil {
		_ = stream.Close()
		return
	}
	switch streamType {
	case conn.StreamTypeTCP, conn.StreamTypeTCPCompressed:
		d := net.Dialer{
			Timeout: tunnelDialTimeout,
			Control: util.SocketBufferControl(util.DefaultTCPSocketBufferSize),
		}
		dst, err := d.DialContext(a.ctx, "tcp", localAddr)
		if err != nil {
			h.Errorf("dial localAddr %s error: %v", localAddr, err)
			_ = stream.SetDeadline(time.Now())
			_ = stream.Close()
			return
		}
		var muxConn net.Conn = conn.WrapMuxStream(stream)
		if streamType == conn.StreamTypeTCPCompressed {
			muxConn = conn.NewCompressedConn(muxConn)
		}
		idx := a.joinedConn.Add(context.Background(), conn.NewWrappedConn("server", muxConn), conn.NewWrappedConn(localAddr, dst))
		conn.JoinConn(muxConn, dst)
		if err := a.joinedConn.Remove(idx); err != nil {
			h.Infof("remove joined conn %d: %v", idx, err)
		}
	case conn.StreamTypeUDP:
		var writeMu sync.Mutex
		senderID := a.udp.setBinarySender(func(sessionID uint32, target string, data []byte) error {
			writeMu.Lock()
			err := conn.WriteBinaryUDP(stream, sessionID, target, data)
			writeMu.Unlock()
			return err
		})
		defer a.udp.clearBinarySender(senderID)
		defer func() {
			_ = stream.SetDeadline(time.Now())
			_ = stream.Close()
		}()
		reader := bufio.NewReaderSize(stream, 64<<10)
		buf := make([]byte, constants.UDPMaxDatagramSize)
		for {
			sessionID, target, payload, err := conn.ReadBinaryUDP(reader, buf)
			if err != nil {
				return
			}
			a.udp.HandleBinary(sessionID, target, payload)
		}
	default:
		_ = stream.Close()
	}
}
