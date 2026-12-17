package agent

import (
	"net"
	"sync"
	"time"

	"github.com/cntechpower/anywhere/internal/log"

	"github.com/cntechpower/anywhere/constants"
	"github.com/cntechpower/anywhere/model"
	"github.com/cntechpower/anywhere/util"
)

// udpManager owns one UDP socket per client session on the agent side. The
// socket is connected to the local service so replies can be read and sent
// back to the server (and finally to the original client).
type udpManager struct {
	mu           sync.Mutex
	sessions     map[uint32]*agentUDPSession
	send         func(*model.RequestMsg) error
	sendBinary   func(sessionID uint32, localAddr string, data []byte) error
	sendBinaryID uint64
	closed       bool
}

type agentUDPSession struct {
	id     uint32
	target string
	conn   *net.UDPConn
}

func newUDPManager() *udpManager {
	return &udpManager{
		sessions: make(map[uint32]*agentUDPSession),
	}
}

func (m *udpManager) setBinarySender(fn func(sessionID uint32, localAddr string, data []byte) error) uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sendBinaryID++
	m.sendBinary = fn
	return m.sendBinaryID
}

func (m *udpManager) clearBinarySender(id uint64) {
	m.mu.Lock()
	if m.sendBinaryID == id {
		m.sendBinary = nil
	}
	m.mu.Unlock()
}

func (m *udpManager) Handle(msg *model.UDPDataMsg) {
	if msg == nil {
		return
	}
	m.HandleBinary(msg.SessionID, msg.LocalAddr, msg.Data)
}

func (m *udpManager) HandleBinary(sessionID uint32, localAddr string, data []byte) {
	s := m.getOrCreate(sessionID, localAddr)
	if s == nil {
		return
	}
	if _, err := s.conn.Write(data); err != nil {
		log.Errorf(log.NewHeader("agentUDP"), "write udp data to %s error: %v", s.target, err)
		m.remove(s)
	}
}

func (m *udpManager) getOrCreate(sessionID uint32, localAddr string) *agentUDPSession {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil
	}
	if s, ok := m.sessions[sessionID]; ok {
		if s.target == localAddr {
			return s
		}
		// The server restarted and reused the session ID for another target;
		// drop the stale session instead of forwarding to the wrong service.
		delete(m.sessions, sessionID)
		_ = s.conn.Close()
	}
	raddr, err := net.ResolveUDPAddr("udp", localAddr)
	if err != nil {
		log.Errorf(log.NewHeader("agentUDP"), "resolve udp addr %s error: %v", localAddr, err)
		return nil
	}
	c, err := net.DialUDP("udp", nil, raddr)
	if err != nil {
		log.Errorf(log.NewHeader("agentUDP"), "dial udp %s error: %v", localAddr, err)
		return nil
	}
	_ = c.SetReadBuffer(util.DefaultUDPSocketBufferSize)
	_ = c.SetWriteBuffer(util.DefaultUDPSocketBufferSize)
	s := &agentUDPSession{id: sessionID, target: localAddr, conn: c}
	m.sessions[sessionID] = s
	go m.readLoop(s)
	return s
}

func (m *udpManager) readLoop(s *agentUDPSession) {
	defer m.remove(s)
	buf := make([]byte, constants.UDPMaxDatagramSize)
	idle := time.Duration(constants.UDPSessionIdleSeconds) * time.Second
	for {
		_ = s.conn.SetReadDeadline(time.Now().Add(idle))
		n, err := s.conn.Read(buf)
		if err != nil {
			return
		}
		m.mu.Lock()
		sendBin := m.sendBinary
		send := m.send
		closed := m.closed
		m.mu.Unlock()
		if closed {
			return
		}
		if sendBin != nil {
			if err := sendBin(s.id, s.target, buf[:n]); err == nil {
				continue
			}
		}
		if send == nil {
			return
		}
		if err := send(model.NewUDPDataRespMsg(s.id, s.target, buf[:n])); err != nil {
			log.Errorf(log.NewHeader("agentUDP"), "send udp response to server error: %v", err)
			return
		}
	}
}

func (m *udpManager) remove(s *agentUDPSession) {
	m.mu.Lock()
	if cur, ok := m.sessions[s.id]; ok && cur == s {
		delete(m.sessions, s.id)
	}
	m.mu.Unlock()
	_ = s.conn.Close()
}

func (m *udpManager) CloseAll() {
	m.mu.Lock()
	m.closed = true
	sessions := make([]*agentUDPSession, 0, len(m.sessions))
	for id, s := range m.sessions {
		sessions = append(sessions, s)
		delete(m.sessions, id)
	}
	m.mu.Unlock()
	for _, s := range sessions {
		_ = s.conn.Close()
	}
}
