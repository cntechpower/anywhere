package p2p

import (
	"bytes"
	"crypto/rand"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

func TestSecureStreamBulkAndTamperRejection(t *testing.T) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}

	cAgent, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	cVisitor, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}

	sAgent, err := NewSecureStream(cAgent, cVisitor.LocalAddr().(*net.UDPAddr), key, RoleAgent)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sAgent.Close() }()

	sVisitor, err := NewSecureStream(cVisitor, cAgent.LocalAddr().(*net.UDPAddr), key, RoleVisitor)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sVisitor.Close() }()

	// Inject a spoofed/forged packet into agent's socket; must be silently ignored.
	spoof, _ := EncodeFrame(TypeData, []byte("this-is-definitely-not-valid-aead-ciphertext"))
	attacker, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = attacker.WriteToUDP(spoof, cAgent.LocalAddr().(*net.UDPAddr))
	_ = attacker.Close()

	// Transfer 256 KiB of random data bidirectionally.
	payload := make([]byte, 256<<10)
	if _, err := rand.Read(payload); err != nil {
		t.Fatal(err)
	}

	var received []byte
	var recvErr error
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		received, recvErr = io.ReadAll(sAgent)
	}()

	if _, err := sVisitor.Write(payload); err != nil {
		t.Fatalf("visitor write: %v", err)
	}
	if err := sVisitor.CloseWrite(); err != nil {
		t.Fatalf("visitor close write: %v", err)
	}
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for SecureStream transfer")
	}
	if recvErr != nil {
		t.Fatalf("agent read: %v", recvErr)
	}
	if !bytes.Equal(received, payload) {
		t.Fatalf("payload mismatch: got %d bytes, want %d bytes", len(received), len(payload))
	}
}

func TestSecureStreamIPMigrationAfterAuth(t *testing.T) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}

	cAgent, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	cOld, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	_ = cOld.Close()
	cMigrated, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}

	sAgent, err := NewSecureStream(cAgent, cOld.LocalAddr().(*net.UDPAddr), key, RoleAgent)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sAgent.Close() }()

	sVisitor, err := NewSecureStream(cMigrated, cAgent.LocalAddr().(*net.UDPAddr), key, RoleVisitor)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sVisitor.Close() }()

	want := []byte("migrated-endpoint-payload")
	if _, err := sVisitor.Write(want); err != nil {
		t.Fatalf("write from migrated socket: %v", err)
	}
	got := make([]byte, len(want))
	if _, err := io.ReadFull(sAgent, got); err != nil {
		t.Fatalf("read after migration: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	if sAgent.RemoteAddr().String() != cMigrated.LocalAddr().String() {
		t.Fatalf("expected peer to migrate to %s, got %s", cMigrated.LocalAddr(), sAgent.RemoteAddr())
	}
}
