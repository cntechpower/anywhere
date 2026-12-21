package conn

import (
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func TestJoinConnWithOptionsRealtimeBytes(t *testing.T) {
	localClient, localServer := net.Pipe()
	remoteClient, remoteServer := net.Pipe()
	defer func() {
		_ = localClient.Close()
		_ = remoteClient.Close()
	}()

	var l2r, r2l atomic.Uint64
	done := make(chan struct{})
	go func() {
		defer close(done)
		JoinConnWithOptions(remoteServer, localServer, 0, func(localToRemoteDelta, remoteToLocalDelta uint64) {
			l2r.Add(localToRemoteDelta)
			r2l.Add(remoteToLocalDelta)
		})
	}()

	payload := []byte("hello-realtime-metrics")
	go func() {
		_, _ = localClient.Write(payload)
	}()

	buf := make([]byte, len(payload))
	if _, err := remoteClient.Read(buf); err != nil {
		t.Fatalf("remote read: %v", err)
	}

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if l2r.Load() == uint64(len(payload)) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := l2r.Load(); got != uint64(len(payload)) {
		t.Fatalf("expected realtime local->remote bytes = %d before close, got %d", len(payload), got)
	}

	_ = localClient.Close()
	_ = remoteClient.Close()
	<-done
}
