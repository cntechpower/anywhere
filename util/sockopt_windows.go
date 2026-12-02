//go:build windows

package util

import "syscall"

const DefaultSocketBufferSize = 1 << 20

func SocketBufferControl(size int) func(network, address string, c syscall.RawConn) error {
	return nil
}
