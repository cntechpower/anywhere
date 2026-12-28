package conn

import (
	"testing"
	"time"
)

func TestRateLimiterThrottles(t *testing.T) {
	// 1 MiB/s with 64 KiB burst: consuming 192 KiB takes ~128ms after initial burst.
	l := NewRateLimiter(1 << 20)
	if l == nil {
		t.Fatal("expected non-nil limiter")
	}
	// Drain initial burst (capped to bytesPerSec=1MiB -> Wait immediately).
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
