package p2p

import (
	"context"
	"net"
	"time"
)

const (
	defaultPunchInterval = 150 * time.Millisecond
	defaultPunchTimeout  = 5 * time.Second
)

// Probe asks rendezvousAddr for this socket's observed public UDP address.
func Probe(ctx context.Context, conn *net.UDPConn, rendezvousAddr *net.UDPAddr, timeout time.Duration) (*net.UDPAddr, error) {
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	pkt, err := EncodeFrame(TypeProbe, nil)
	if err != nil {
		return nil, err
	}
	if _, err := conn.WriteToUDP(pkt, rendezvousAddr); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(timeout)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	_ = conn.SetReadDeadline(deadline)
	defer func() { _ = conn.SetReadDeadline(time.Time{}) }()

	buf := make([]byte, HeaderSize+MaxPayloadSize)
	for {
		n, _, err := conn.ReadFromUDP(buf)
		if err != nil {
			return nil, err
		}
		t, payload, err := DecodeFrame(buf[:n])
		if err != nil || t != TypeProbeReply {
			continue
		}
		return net.ResolveUDPAddr("udp", string(payload))
	}
}

// RequestPair registers this socket with the rendezvous server under token and
// blocks until the peer's observed public UDP address is delivered.
func RequestPair(ctx context.Context, conn *net.UDPConn, rendezvousAddr *net.UDPAddr, role byte, token string, timeout time.Duration) (*net.UDPAddr, error) {
	if timeout <= 0 {
		timeout = defaultPunchTimeout
	}
	pkt, err := EncodePairReq(role, token)
	if err != nil {
		return nil, err
	}
	if _, err := conn.WriteToUDP(pkt, rendezvousAddr); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(timeout)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	buf := make([]byte, HeaderSize+MaxPayloadSize)
	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if time.Now().After(deadline) {
			return nil, ErrPunchTimeout
		}
		_ = conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		n, _, err := conn.ReadFromUDP(buf)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				_, _ = conn.WriteToUDP(pkt, rendezvousAddr)
				continue
			}
			_ = conn.SetReadDeadline(time.Time{})
			return nil, err
		}
		t, payload, err := DecodeFrame(buf[:n])
		if err != nil || t != TypePairReady {
			continue
		}
		tok, peer, err := DecodePairReady(payload)
		if err != nil || tok != token {
			continue
		}
		_ = conn.SetReadDeadline(time.Time{})
		return peer, nil
	}
}

// HolePunch sends periodic UDP Punch probes to peerAddr until a matching
// PunchAck or Punch is received (and echoed with PunchAck). Returns
// ErrPunchTimeout when a direct path cannot be established so callers can fall
// back to the relay path.
func HolePunch(ctx context.Context, conn *net.UDPConn, peerAddr *net.UDPAddr, token string, timeout time.Duration) (*net.UDPAddr, error) {
	if timeout <= 0 {
		timeout = defaultPunchTimeout
	}
	punchPkt, err := EncodeFrame(TypePunch, []byte(token))
	if err != nil {
		return nil, err
	}
	ackPkt, err := EncodeFrame(TypePunchAck, []byte(token))
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(timeout)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	defer func() { _ = conn.SetReadDeadline(time.Time{}) }()

	buf := make([]byte, HeaderSize+MaxPayloadSize)
	lastSend := time.Time{}
	gotPeerPunch := false
	gotAck := false
	confirmed := peerAddr

	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if time.Now().After(deadline) {
			return nil, ErrPunchTimeout
		}
		if time.Since(lastSend) >= defaultPunchInterval {
			_, _ = conn.WriteToUDP(punchPkt, confirmed)
			if gotPeerPunch {
				_, _ = conn.WriteToUDP(ackPkt, confirmed)
			}
			lastSend = time.Now()
		}
		_ = conn.SetReadDeadline(time.Now().Add(defaultPunchInterval))
		n, remote, err := conn.ReadFromUDP(buf)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return nil, err
		}
		t, payload, err := DecodeFrame(buf[:n])
		if err != nil || string(payload) != token {
			continue
		}
		switch t {
		case TypePunch:
			gotPeerPunch = true
			confirmed = remote
			_, _ = conn.WriteToUDP(ackPkt, remote)
		case TypePunchAck:
			gotAck = true
			confirmed = remote
		}
		if gotAck && gotPeerPunch {
			// Send one final ack so the peer can also exit promptly.
			_, _ = conn.WriteToUDP(ackPkt, confirmed)
			return confirmed, nil
		}
	}
}
