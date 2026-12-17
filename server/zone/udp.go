package zone

import (
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cntechpower/anywhere/constants"
	"github.com/cntechpower/anywhere/internal/log"
	"github.com/cntechpower/anywhere/internal/metrics"
	"github.com/cntechpower/anywhere/model"
)

// nextUDPSessionID allocates process-wide unique UDP session IDs so multiple
// UDP proxy configs in the same zone never collide on the agent side.
var nextUDPSessionID atomic.Uint32

const udpPooledBufSize = 4096

var udpBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, udpPooledBufSize)
		return &b
	},
}

type udpOutbound struct {
	session *udpSession
	payload []byte
	pooled  *[]byte
}

type udpSession struct {
	id         uint32
	clientAddr *net.UDPAddr
	lastActive atomic.Int64 // unix nano

	agentMu sync.Mutex
	agentID string
}

func (s *udpSession) touch() { s.lastActive.Store(time.Now().UnixNano()) }

func (s *udpSession) idleSince() time.Duration {
	return time.Since(time.Unix(0, s.lastActive.Load()))
}

func (s *udpSession) getAgentID() string {
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	return s.agentID
}

func (s *udpSession) setAgentID(id string) {
	s.agentMu.Lock()
	s.agentID = id
	s.agentMu.Unlock()
}

// udpProxy keeps the state of one UDP listener: which client endpoint maps to
// which session ID and how to send datagrams towards the agent.
type udpProxy struct {
	cfg      *ProxyConfigStats
	listener *net.UDPConn
	sendFn   func(preferredAgentID string, sessionID uint32, data []byte) (string, error)
	onAdd    func(sessionID uint32)
	onDel    func(sessionID uint32)
	h        *log.Header

	mu     sync.Mutex
	byID   map[uint32]*udpSession
	byAddr map[string]*udpSession

	queue     chan udpOutbound
	done      chan struct{}
	closeOnce sync.Once
}

func newUDPProxy(
	cfg *ProxyConfigStats,
	listener *net.UDPConn,
	sendFn func(preferredAgentID string, sessionID uint32, data []byte) (string, error),
	onAdd func(sessionID uint32),
	onDel func(sessionID uint32),
) *udpProxy {
	p := &udpProxy{
		cfg:      cfg,
		listener: listener,
		sendFn:   sendFn,
		onAdd:    onAdd,
		onDel:    onDel,
		h:        log.NewHeader("udp:" + cfg.LocalAddr),
		byID:     make(map[uint32]*udpSession),
		byAddr:   make(map[string]*udpSession),
		queue:    make(chan udpOutbound, constants.UDPDataChannelBuffer),
		done:     make(chan struct{}),
	}
	go p.writeLoop()
	go p.cleanupLoop()
	return p
}

func (p *udpProxy) session(client *net.UDPAddr) *udpSession {
	key := client.String()
	p.mu.Lock()
	if s, ok := p.byAddr[key]; ok {
		p.mu.Unlock()
		s.touch()
		return s
	}
	id := nextUDPSessionID.Add(1)
	if id == 0 {
		id = nextUDPSessionID.Add(1)
	}
	s := &udpSession{id: id, clientAddr: client}
	s.touch()
	p.byID[id] = s
	p.byAddr[key] = s
	p.mu.Unlock()
	if p.onAdd != nil {
		p.onAdd(id)
	}
	p.cfg.AddConnectCount(1)
	metrics.TunnelActiveConnections.WithLabelValues(p.cfg.UserName, p.cfg.ZoneName, strconv.Itoa(p.cfg.RemotePort), "udp").Inc()
	return s
}

func (p *udpProxy) hasSession(id uint32) bool {
	p.mu.Lock()
	_, ok := p.byID[id]
	p.mu.Unlock()
	return ok
}

func (p *udpProxy) handleDatagram(data []byte, client *net.UDPAddr) {
	s := p.session(client)
	var payload []byte
	var pooled *[]byte
	if len(data) <= udpPooledBufSize {
		pooled = udpBufPool.Get().(*[]byte)
		payload = (*pooled)[:len(data)]
	} else {
		payload = make([]byte, len(data))
	}
	copy(payload, data)
	select {
	case p.queue <- udpOutbound{session: s, payload: payload, pooled: pooled}:
		p.cfg.AddNetworkFlow(0, uint64(len(data)))
		metrics.TunnelBytesTotal.WithLabelValues(p.cfg.UserName, p.cfg.ZoneName, strconv.Itoa(p.cfg.RemotePort), "udp", "out").Add(float64(len(data)))
	default:
		if pooled != nil {
			udpBufPool.Put(pooled)
		}
		// UDP is lossy by design; never block the reader.
		p.cfg.AddConnectRejectedCount(1)
		metrics.UDPDropsTotal.WithLabelValues(p.cfg.ZoneName, "queue_full").Inc()
	}
}

// handleResponse routes a datagram coming back from the agent to the client
// endpoint that started the session.
func (p *udpProxy) handleResponse(msg *model.UDPDataMsg) {
	p.mu.Lock()
	s, ok := p.byID[msg.SessionID]
	p.mu.Unlock()
	if !ok {
		return
	}
	s.touch()
	// 先记账再回写：客户端可能在 WriteToUDP 返回的同一瞬间读到数据并断言统计，
	// 放在写之后会让测试/调用方看到“已收到响应但流量为 0”的瞬态。
	p.cfg.AddNetworkFlow(uint64(len(msg.Data)), 0)
	metrics.TunnelBytesTotal.WithLabelValues(p.cfg.UserName, p.cfg.ZoneName, strconv.Itoa(p.cfg.RemotePort), "udp", "in").Add(float64(len(msg.Data)))
	if _, err := p.listener.WriteToUDP(msg.Data, s.clientAddr); err != nil {
		p.h.Errorf("write udp response to %s error: %v", s.clientAddr, err)
	}
}

func (p *udpProxy) writeLoop() {
	for {
		select {
		case <-p.done:
			return
		case pkt := <-p.queue:
			preferred := pkt.session.getAgentID()
			usedAgent, err := p.sendFn(preferred, pkt.session.id, pkt.payload)
			if pkt.pooled != nil {
				udpBufPool.Put(pkt.pooled)
			}
			if err != nil {
				p.h.Errorf("send udp datagram to agent error: %v", err)
				metrics.UDPDropsTotal.WithLabelValues(p.cfg.ZoneName, "send_error").Inc()
				continue
			}
			if usedAgent != "" && usedAgent != preferred {
				pkt.session.setAgentID(usedAgent)
			}
		}
	}
}

func (p *udpProxy) cleanupLoop() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	idle := constants.UDPSessionIdleSeconds * time.Second
	for {
		select {
		case <-p.done:
			return
		case <-ticker.C:
			var expired []uint32
			p.mu.Lock()
			for id, s := range p.byID {
				if s.idleSince() < idle {
					continue
				}
				delete(p.byID, id)
				delete(p.byAddr, s.clientAddr.String())
				expired = append(expired, id)
			}
			p.mu.Unlock()
			if len(expired) > 0 {
				metrics.TunnelActiveConnections.WithLabelValues(p.cfg.UserName, p.cfg.ZoneName, strconv.Itoa(p.cfg.RemotePort), "udp").Sub(float64(len(expired)))
			}
			if p.onDel != nil {
				for _, id := range expired {
					p.onDel(id)
				}
			}
		}
	}
}

func (p *udpProxy) Close() {
	p.closeOnce.Do(func() {
		close(p.done)
		_ = p.listener.Close()
		var ids []uint32
		p.mu.Lock()
		for id := range p.byID {
			ids = append(ids, id)
			delete(p.byID, id)
		}
		p.byAddr = make(map[string]*udpSession)
		p.mu.Unlock()
		if len(ids) > 0 {
			metrics.TunnelActiveConnections.WithLabelValues(p.cfg.UserName, p.cfg.ZoneName, strconv.Itoa(p.cfg.RemotePort), "udp").Sub(float64(len(ids)))
		}
		if p.onDel != nil {
			for _, id := range ids {
				p.onDel(id)
			}
		}
	})
}

func (p *udpProxy) snapshotSessions() []*model.JoinedConnListItem {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.byID) == 0 {
		return nil
	}
	res := make([]*model.JoinedConnListItem, 0, len(p.byID))
	for _, s := range p.byID {
		lastActive := time.Unix(0, s.lastActive.Load())
		res = append(res, &model.JoinedConnListItem{
			ID:            uint(s.id),
			CreatedAt:     lastActive,
			UserName:      p.cfg.UserName,
			ZoneName:      p.cfg.ZoneName,
			SrcName:       "udp-client",
			DstName:       p.cfg.LocalAddr,
			SrcRemoteAddr: s.clientAddr.String(),
			SrcLocalAddr:  p.listener.LocalAddr().String(),
			DstRemoteAddr: s.getAgentID(),
			DstLocalAddr:  p.cfg.LocalAddr,
		})
	}
	return res
}
