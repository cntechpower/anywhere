//go:build !windows

package util

import "syscall"

// DefaultSocketBufferSize is the 1MiB read/write socket buffer applied before
// listen/connect so TCP Window Scale is negotiated with the larger window.
const DefaultSocketBufferSize = 1 << 20

// SocketBufferControl returns a net.Dialer / net.ListenConfig Control callback
// that sets SO_RCVBUF and SO_SNDBUF prior to connect/listen.
func SocketBufferControl(size int) func(network, address string, c syscall.RawConn) error {
	return func(_, _ string, c syscall.RawConn) error {
		if size <= 0 {
			return nil
		}
		return c.Control(func(fd uintptr) {
			// Best-effort: the kernel may clamp to net.core.rmem_max / wmem_max.
			_ = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF, size)
			_ = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_SNDBUF, size)
		})
	}
}
