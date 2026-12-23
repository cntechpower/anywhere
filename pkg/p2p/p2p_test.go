package p2p

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"
)

func TestFrameRoundTripAndValidation(t *testing.T) {
	raw, err := EncodeFrame(TypeData, []byte("hello-p2p"))
	if err != nil {
		t.Fatalf("EncodeFrame: %v", err)
	}
	typ, payload, err := DecodeFrame(raw)
	if err != nil {
		t.Fatalf("DecodeFrame: %v", err)
	}
	if typ != TypeData || string(payload) != "hello-p2p" {
		t.Fatalf("got (%v, %q)", typ, string(payload))
	}
	if _, _, err := DecodeFrame([]byte("BAD")); !errors.Is(err, ErrInvalidPacket) {
		t.Fatalf("expected ErrInvalidPacket, got %v", err)
	}
}

func TestRendezvousAndHolePunchEndToEnd(t *testing.T) {
	srv, err := ListenRendezvous("127.0.0.1:0")
	if err != nil {
		t.Fatalf("ListenRendezvous: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer func() { _ = srv.Close() }()
	go func() { _ = srv.Serve(ctx) }()

	rvAddr := srv.Addr().(*net.UDPAddr)

	agentConn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = agentConn.Close() }()

	visitorConn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = visitorConn.Close() }()

	// 1. Probe observes public UDP endpoint.
	observed, err := Probe(ctx, agentConn, rvAddr, 2*time.Second)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if observed.Port != agentConn.LocalAddr().(*net.UDPAddr).Port {
		t.Fatalf("observed port %d != local %d", observed.Port, agentConn.LocalAddr().(*net.UDPAddr).Port)
	}

	// 2. Pair via rendezvous and punch direct path concurrently.
	const token = "tok-e2e-001"
	var wg sync.WaitGroup
	var agentPeer, visitorPeer *net.UDPAddr
	var agentErr, visitorErr error

	wg.Add(2)
	go func() {
		defer wg.Done()
		p, err := RequestPair(ctx, agentConn, rvAddr, RoleAgent, token, 3*time.Second)
		if err != nil {
			agentErr = err
			return
		}
		agentPeer, agentErr = HolePunch(ctx, agentConn, p, token, 3*time.Second)
	}()
	go func() {
		defer wg.Done()
		p, err := RequestPair(ctx, visitorConn, rvAddr, RoleVisitor, token, 3*time.Second)
		if err != nil {
			visitorErr = err
			return
		}
		visitorPeer, visitorErr = HolePunch(ctx, visitorConn, p, token, 3*time.Second)
	}()
	wg.Wait()

	if agentErr != nil || visitorErr != nil {
		t.Fatalf("punch failed: agent=%v visitor=%v", agentErr, visitorErr)
	}

	// 3. Exchange direct data over the punched path.
	dataPkt, err := EncodeFrame(TypeData, []byte("direct-ping"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := visitorConn.WriteToUDP(dataPkt, visitorPeer); err != nil {
		t.Fatal(err)
	}
	_ = agentConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, HeaderSize+MaxPayloadSize)
	for {
		n, _, err := agentConn.ReadFromUDP(buf)
		if err != nil {
			t.Fatalf("agent read direct data: %v", err)
		}
		typ, payload, err := DecodeFrame(buf[:n])
		if err != nil || typ != TypeData {
			continue
		}
		if string(payload) != "direct-ping" {
			t.Fatalf("unexpected direct payload: %q", string(payload))
		}
		break
	}
	if agentPeer == nil {
		t.Fatal("expected non-nil agentPeer")
	}
}

func TestHolePunchTimeoutFallback(t *testing.T) {
	c, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()

	// Unreachable peer port (nothing listening) should return ErrPunchTimeout cleanly.
	dead := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1}
	_, err = HolePunch(context.Background(), c, dead, "tok-timeout", 300*time.Millisecond)
	if !errors.Is(err, ErrPunchTimeout) {
		t.Fatalf("expected ErrPunchTimeout, got %v", err)
	}
}
