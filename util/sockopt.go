//go:build !windows

package util

import "syscall"

// DefaultTCPSocketBufferSize is 0 so the OS kernel TCP auto-tuning
// (tcp_rmem / tcp_wmem) manages window scaling freely without being clamped
// to net.core.rmem_max (often 208KiB by default on Linux).
const DefaultTCPSocketBufferSize = 0

// DefaultUDPSocketBufferSize is the 4MiB read/write socket buffer for UDP
// sockets, which lack kernel auto-tuning and drop bursts at default sizes.
const DefaultUDPSocketBufferSize = 4 << 20

// DefaultSocketBufferSize is kept for backwards compatibility; TCP sockets
// default to OS auto-tuning (0).
const DefaultSocketBufferSize = DefaultTCPSocketBufferSize

// SocketBufferControl returns a net.Dialer / net.ListenConfig Control callback
// that sets SO_RCVBUF and SO_SNDBUF prior to connect/listen when size > 0.
// When size <= 0, it returns nil so kernel auto-tuning stays active.
func SocketBufferControl(size int) func(network, address string, c syscall.RawConn) error {
	if size <= 0 {
		return nil
	}
	return func(_, _ string, c syscall.RawConn) error {
		return c.Control(func(fd uintptr) {
			// Best-effort: the kernel may clamp to net.core.rmem_max / wmem_max.
			_ = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF, size)
			_ = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_SNDBUF, size)
		})
	}
}
