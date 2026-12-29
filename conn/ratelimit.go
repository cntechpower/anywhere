package conn

import (
	"net"
	"sync"
	"time"
)

// RateLimiter is a lightweight, zero-dependency token-bucket byte rate limiter.
type RateLimiter struct {
	mu         sync.Mutex
	bytesPerS  float64
	burst      float64
	tokens     float64
	lastRefill time.Time
}

// NewRateLimiter creates a limiter allowing bytesPerSec throughput with a
// burst equal to one second (minimum 64 KiB). Non-positive rate returns nil.
func NewRateLimiter(bytesPerSec int64) *RateLimiter {
	if bytesPerSec <= 0 {
		return nil
	}
	burst := float64(bytesPerSec)
	if burst < 64<<10 {
		burst = 64 << 10
	}
	return &RateLimiter{
		bytesPerS:  float64(bytesPerSec),
		burst:      burst,
		tokens:     burst,
		lastRefill: time.Now(),
	}
}

// Wait blocks until n bytes are permitted by the token bucket.
func (l *RateLimiter) Wait(n int) {
	if l == nil || n <= 0 {
		return
	}
	need := float64(n)
	for {
		l.mu.Lock()
		now := time.Now()
		elapsed := now.Sub(l.lastRefill).Seconds()
		if elapsed > 0 {
			l.tokens += elapsed * l.bytesPerS
			if l.tokens > l.burst {
				l.tokens = l.burst
			}
			l.lastRefill = now
		}
		if l.tokens >= need || need > l.burst && l.tokens >= l.burst {
			take := need
			if take > l.tokens {
				take = l.tokens
			}
			l.tokens -= take
			l.mu.Unlock()
			return
		}
		deficit := need - l.tokens
		if deficit > l.burst {
			deficit = l.burst
		}
		waitDur := time.Duration(deficit / l.bytesPerS * float64(time.Second))
		if waitDur < time.Millisecond {
			waitDur = time.Millisecond
		}
		l.mu.Unlock()
		time.Sleep(waitDur)
	}
}

// RateLimitedConn wraps a net.Conn with optional per-write token-bucket rate limiting.
type RateLimitedConn struct {
	net.Conn
	limiter *RateLimiter
}

// WrapRateLimitedConn returns c unchanged when kbps <= 0.
// kbps is in KiB/s (1024 bytes/s).
func WrapRateLimitedConn(c net.Conn, kbps int) net.Conn {
	if kbps <= 0 {
		return c
	}
	return &RateLimitedConn{
		Conn:    c,
		limiter: NewRateLimiter(int64(kbps) * 1024),
	}
}

func (c *RateLimitedConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	if n > 0 {
		c.limiter.Wait(n)
	}
	return n, err
}

func (c *RateLimitedConn) CloseWrite() error {
	if halfCloseWrite(c.Conn) {
		return nil
	}
	return c.Conn.Close()
}
