package conn

import (
	"net"
	"testing"
	"time"
)

func TestRateLimiterThrottles(t *testing.T) {
	// 1 MiB/s with 1 MiB burst: draining 1 MiB then waiting for 64 KiB takes ~62.5ms.
	l := NewRateLimiter(1 << 20)
	if l == nil {
		t.Fatal("expected non-nil limiter")
	}
	l.Wait(1 << 20)
	start := time.Now()
	l.Wait(64 << 10)
	elapsed := time.Since(start)
	if elapsed < 40*time.Millisecond {
		t.Fatalf("expected throttling delay >= 40ms, got %v", elapsed)
	}
	if NewRateLimiter(0) != nil {
		t.Fatal("expected nil limiter for zero rate")
	}
}

func TestWrapRateLimitedConnUnits(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	if got := WrapRateLimitedConn(a, 0); got != a {
		t.Fatal("expected unwrapped conn when kbps == 0")
	}
	wrapped, ok := WrapRateLimitedConn(a, 1024).(*RateLimitedConn)
	if !ok {
		t.Fatal("expected *RateLimitedConn when kbps > 0")
	}
	if got, want := wrapped.limiter.bytesPerS, float64(1024*1024); got != want {
		t.Fatalf("expected bytesPerS=%v (1024 KiB/s), got %v", want, got)
	}
}
