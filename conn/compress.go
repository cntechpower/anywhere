package conn

import (
	"net"
	"sync"

	"github.com/golang/snappy"
)

// CompressedConn wraps a net.Conn with Snappy stream compression.
// Each Write flushes immediately so interactive protocols (SSH, VNC) never
// stall waiting for a writer buffer to fill.
type CompressedConn struct {
	net.Conn
	wMu sync.Mutex
	w   *snappy.Writer
	r   *snappy.Reader
}

// NewCompressedConn wraps c with Snappy compression on both directions.
func NewCompressedConn(c net.Conn) *CompressedConn {
	return &CompressedConn{
		Conn: c,
		w:    snappy.NewBufferedWriter(c),
		r:    snappy.NewReader(c),
	}
}

func (c *CompressedConn) Read(p []byte) (int, error) {
	return c.r.Read(p)
}

func (c *CompressedConn) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	c.wMu.Lock()
	defer c.wMu.Unlock()
	n, err := c.w.Write(p)
	if err != nil {
		return n, err
	}
	if err := c.w.Flush(); err != nil {
		return n, err
	}
	return n, nil
}

// CloseWrite flushes any buffered compressed bytes and half-closes the
// underlying connection if supported.
func (c *CompressedConn) CloseWrite() error {
	c.wMu.Lock()
	_ = c.w.Flush()
	c.wMu.Unlock()
	if halfCloseWrite(c.Conn) {
		return nil
	}
	return c.Conn.Close()
}

// Close flushes pending compressed bytes before closing the underlying conn.
func (c *CompressedConn) Close() error {
	c.wMu.Lock()
	_ = c.w.Flush()
	c.wMu.Unlock()
	return c.Conn.Close()
}
