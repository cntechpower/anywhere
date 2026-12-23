package server

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"

	"github.com/cntechpower/anywhere/dao/config"
	"github.com/cntechpower/anywhere/model"
)

// SetP2PRendezvousAddr configures the advertised UDP rendezvous host:port sent
// to both agents and visitors during P2P hole punching.
func (s *Server) SetP2PRendezvousAddr(addr string) {
	s.p2pMu.Lock()
	s.p2pRendezvousAddr = addr
	s.p2pMu.Unlock()
}

// P2PRendezvousAddr returns the configured rendezvous address, or empty if disabled.
func (s *Server) P2PRendezvousAddr() string {
	s.p2pMu.RLock()
	defer s.p2pMu.RUnlock()
	return s.p2pRendezvousAddr
}

// RequestP2PPunchById validates rule state and whitelist, generates a one-time
// token + ephemeral 32-byte ChaCha20-Poly1305 session key, and signals the
// zone's online agent to join the UDP rendezvous session.
func (s *Server) RequestP2PPunchById(ctx context.Context, id uint, clientIP string) (*model.P2PPunchReqMsg, error) {
	rvAddr := s.P2PRendezvousAddr()
	if rvAddr == "" {
		return nil, fmt.Errorf("%w: p2p rendezvous server is not enabled (start anywhered with --p2p-port)", model.ErrConflict)
	}
	pc, err := config.GetById(int64(id))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", model.ErrNotFound, err)
	}
	if !pc.IsEnabled() {
		return nil, fmt.Errorf("%w: proxy rule %d is paused", model.ErrConflict, id)
	}
	if !pc.IsPreferP2P() {
		return nil, fmt.Errorf("%w: prefer_p2p is not enabled for proxy rule %d", model.ErrConflict, id)
	}
	z, ok := s.getZone(pc.UserName, pc.ZoneName)
	if !ok {
		return nil, fmt.Errorf("%w: zone %s not online", model.ErrConflict, pc.ZoneName)
	}

	var tokenBytes [16]byte
	if _, err := rand.Read(tokenBytes[:]); err != nil {
		return nil, fmt.Errorf("generate p2p token: %w", err)
	}
	var keyBytes [32]byte
	if _, err := rand.Read(keyBytes[:]); err != nil {
		return nil, fmt.Errorf("generate p2p session key: %w", err)
	}

	msg := &model.P2PPunchReqMsg{
		Token:          hex.EncodeToString(tokenBytes[:]),
		SessionKey:     base64.StdEncoding.EncodeToString(keyBytes[:]),
		RendezvousAddr: rvAddr,
		LocalAddr:      pc.LocalAddr,
		RemotePort:     pc.RemotePort,
	}
	if err := z.RequestP2PPunch(ctx, pc.RemotePort, pc.LocalAddr, clientIP, msg); err != nil {
		return nil, err
	}
	return msg, nil
}
