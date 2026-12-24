package conn

import (
	"bytes"
	"io"
	"net"
	"sync"
	"testing"
)

func TestCompressedConnRoundTripAndInteractiveFlush(t *testing.T) {
	a, b := net.Pipe()
	ca := NewCompressedConn(a)
	cb := NewCompressedConn(b)
	defer func() { _ = ca.Close(); _ = cb.Close() }()

	// 1. Interactive small write must arrive immediately without waiting for buffer fill.
	msg := []byte("ssh-ping")
	errCh := make(chan error, 1)
	go func() {
		_, err := ca.Write(msg)
		errCh <- err
	}()
	buf := make([]byte, len(msg))
	if _, err := io.ReadFull(cb, buf); err != nil {
		t.Fatalf("read interactive msg: %v", err)
	}
	if err := <-errCh; err != nil {
		t.Fatalf("write interactive msg: %v", err)
	}
	if !bytes.Equal(buf, msg) {
		t.Fatalf("got %q, want %q", buf, msg)
	}

	// 2. Bulk repetitive data round-trips cleanly with half-close.
	bulk := bytes.Repeat([]byte("anywhere-snappy-test-payload-0123456789\n"), 4096)
	var got []byte
	var rerr error
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		got, rerr = io.ReadAll(cb)
	}()
	if _, err := ca.Write(bulk); err != nil {
		t.Fatalf("write bulk: %v", err)
	}
	if err := ca.CloseWrite(); err != nil {
		t.Fatalf("close write: %v", err)
	}
	wg.Wait()
	if rerr != nil {
		t.Fatalf("read bulk: %v", rerr)
	}
	if !bytes.Equal(got, bulk) {
		t.Fatalf("bulk mismatch: got %d bytes, want %d bytes", len(got), len(bulk))
	}
}
