//go:build windows

package util

import "syscall"

const (
	DefaultTCPSocketBufferSize = 0
	DefaultUDPSocketBufferSize = 4 << 20
	DefaultSocketBufferSize    = DefaultTCPSocketBufferSize
)

func SocketBufferControl(size int) func(network, address string, c syscall.RawConn) error {
	return nil
}
