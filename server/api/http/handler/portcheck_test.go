package handler

import (
	"net"
	"testing"
)

func TestCanBindAndPickFreePort(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	busyPort := ln.Addr().(*net.TCPAddr).Port

	if canBindPort("tcp", "127.0.0.1", busyPort) {
		t.Fatalf("expected busy port %d to be unavailable", busyPort)
	}
	free := pickFreePort("tcp", "127.0.0.1", map[int]bool{busyPort: true})
	if free <= 0 || free == busyPort {
		t.Fatalf("expected valid free port != %d, got %d", busyPort, free)
	}
	if !canBindPort("tcp", "127.0.0.1", free) {
		t.Fatalf("suggested port %d should be bindable", free)
	}
}
