package conn

import (
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// activityConn sets a shared activity flag on every non-empty read or write
// without calling time.Now() on the hot path.
type activityConn struct {
	net.Conn
	active *atomic.Bool
}

func (a *activityConn) Read(p []byte) (int, error) {
	n, err := a.Conn.Read(p)
	if n > 0 && !a.active.Load() {
		a.active.Store(true)
	}
	return n, err
}

func (a *activityConn) Write(p []byte) (int, error) {
	n, err := a.Conn.Write(p)
	if n > 0 && !a.active.Load() {
		a.active.Store(true)
	}
	return n, err
}

type closeWriter interface {
	CloseWrite() error
}

// halfCloseWrite attempts a graceful TCP/TLS half-close on dst. It returns true
// when half-close is supported so the peer direction can finish draining
// in-flight data; otherwise callers fall back to closing both connections.
func halfCloseWrite(c net.Conn) bool {
	if ac, ok := c.(*activityConn); ok {
		c = ac.Conn
	}
	cw, ok := c.(closeWriter)
	if !ok {
		return false
	}
	_ = cw.CloseWrite()
	return true
}

// relayCopyBufferSize is the per-direction copy buffer used by JoinConn*.
const relayCopyBufferSize = 128 << 10

var relayBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, relayCopyBufferSize)
		return &b
	},
}

// JoinConn bridges two connections and returns the number of bytes copied
// local->remote and remote->local. Both connections are closed when either
// direction finishes or fails.
func JoinConn(remote, local net.Conn) (localToRemoteBytes, remoteToLocalBytes uint64) {
	return JoinConnWithIdleTimeout(remote, local, 0)
}

// JoinConnWithIdleTimeout is JoinConn with an optional idle timeout: if no data
// flows in either direction for longer than idle, both connections are closed.
// A zero or negative idle disables the timeout (long lived tunnels such as SSH).
func JoinConnWithIdleTimeout(remote, local net.Conn, idle time.Duration) (localToRemoteBytes, remoteToLocalBytes uint64) {
	if remote == nil || local == nil {
		return 0, 0
	}
	remoteC, localC := remote, local
	var done chan struct{}
	if idle > 0 {
		var active atomic.Bool
		lastActive := time.Now()
		remoteC = &activityConn{Conn: remote, active: &active}
		localC = &activityConn{Conn: local, active: &active}
		done = make(chan struct{})
		interval := idle / 4
		if interval < 5*time.Millisecond {
			interval = 5 * time.Millisecond
		} else if interval > time.Second {
			interval = time.Second
		}
		go func() {
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-done:
					return
				case <-ticker.C:
					if active.Swap(false) {
						lastActive = time.Now()
						continue
					}
					if time.Since(lastActive) >= idle {
						_ = remote.Close()
						_ = local.Close()
						return
					}
				}
			}
		}()
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	var localToRemote, remoteToLocal int64

	copyDir := func(dst, src net.Conn, counter *int64) {
		defer wg.Done()
		// 128KiB per direction pooled via sync.Pool: reduces syscalls and TLS
		// record overhead for bulk traffic without per-connection heap churn.
		bufPtr := relayBufPool.Get().(*[]byte)
		n, err := io.CopyBuffer(dst, src, *bufPtr)
		relayBufPool.Put(bufPtr)
		mu.Lock()
		*counter = n
		mu.Unlock()
		// On a clean EOF, prefer half-close (CloseWrite) so in-flight data in
		// the reverse direction is not truncated; otherwise close both sides
		// immediately to unblock the peer direction.
		if err == nil && halfCloseWrite(dst) {
			return
		}
		_ = src.Close()
		_ = dst.Close()
	}

	wg.Add(2)
	go copyDir(remoteC, localC, &localToRemote)
	go copyDir(localC, remoteC, &remoteToLocal)
	wg.Wait()
	_ = remote.Close()
	_ = local.Close()
	if done != nil {
		close(done)
	}

	mu.Lock()
	defer mu.Unlock()
	if localToRemote > 0 {
		localToRemoteBytes = uint64(localToRemote)
	}
	if remoteToLocal > 0 {
		remoteToLocalBytes = uint64(remoteToLocal)
	}
	return localToRemoteBytes, remoteToLocalBytes
}
