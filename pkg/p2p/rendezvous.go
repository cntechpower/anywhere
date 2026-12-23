package p2p

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"
)

const defaultPairTTL = 30 * time.Second

type pendingPair struct {
	agentAddr   *net.UDPAddr
	visitorAddr *net.UDPAddr
	updatedAt   time.Time
}

// RendezvousServer is a lightweight UDP coordinator that observes peers'
// public UDP addresses and pairs agents and visitors sharing a session token.
type RendezvousServer struct {
	conn *net.UDPConn
	ttl  time.Duration

	mu    sync.Mutex
	pairs map[string]*pendingPair
}

// ListenRendezvous binds a UDP rendezvous socket on addr (e.g. ":1112").
func ListenRendezvous(addr string) (*RendezvousServer, error) {
	uaddr, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return nil, fmt.Errorf("resolve rendezvous addr %q: %w", addr, err)
	}
	conn, err := net.ListenUDP("udp", uaddr)
	if err != nil {
		return nil, fmt.Errorf("listen rendezvous udp %q: %w", addr, err)
	}
	return &RendezvousServer{
		conn:  conn,
		ttl:   defaultPairTTL,
		pairs: make(map[string]*pendingPair),
	}, nil
}

// Addr returns the bound local UDP address.
func (s *RendezvousServer) Addr() net.Addr {
	return s.conn.LocalAddr()
}

// Close stops the rendezvous server immediately.
func (s *RendezvousServer) Close() error {
	return s.conn.Close()
}

// Serve runs the UDP rendezvous loop until ctx is canceled or Close is called.
func (s *RendezvousServer) Serve(ctx context.Context) error {
	go func() {
		<-ctx.Done()
		_ = s.conn.Close()
	}()
	buf := make([]byte, HeaderSize+MaxPayloadSize)
	for {
		n, remote, err := s.conn.ReadFromUDP(buf)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		t, payload, err := DecodeFrame(buf[:n])
		if err != nil {
			continue
		}
		switch t {
		case TypeProbe:
			reply, err := EncodeFrame(TypeProbeReply, []byte(remote.String()))
			if err == nil {
				_, _ = s.conn.WriteToUDP(reply, remote)
			}
		case TypePairReq:
			role, token, err := DecodePairReq(payload)
			if err != nil {
				continue
			}
			s.handlePair(role, token, remote)
		}
	}
}

func (s *RendezvousServer) handlePair(role byte, token string, remote *net.UDPAddr) {
	now := time.Now()
	var agentAddr, visitorAddr *net.UDPAddr

	s.mu.Lock()
	// Opportunistically evict expired pending entries.
	if len(s.pairs) > 256 {
		for k, p := range s.pairs {
			if now.Sub(p.updatedAt) > s.ttl {
				delete(s.pairs, k)
			}
		}
	}
	p := s.pairs[token]
	if p == nil || now.Sub(p.updatedAt) > s.ttl {
		p = &pendingPair{}
		s.pairs[token] = p
	}
	cp := &net.UDPAddr{IP: append([]byte(nil), remote.IP...), Port: remote.Port, Zone: remote.Zone}
	if role == RoleAgent {
		p.agentAddr = cp
	} else {
		p.visitorAddr = cp
	}
	p.updatedAt = now
	if p.agentAddr != nil && p.visitorAddr != nil {
		agentAddr = p.agentAddr
		visitorAddr = p.visitorAddr
		delete(s.pairs, token)
	}
	s.mu.Unlock()

	if agentAddr == nil || visitorAddr == nil {
		return
	}
	if pkt, err := EncodePairReady(token, visitorAddr); err == nil {
		_, _ = s.conn.WriteToUDP(pkt, agentAddr)
	}
	if pkt, err := EncodePairReady(token, agentAddr); err == nil {
		_, _ = s.conn.WriteToUDP(pkt, visitorAddr)
	}
}
