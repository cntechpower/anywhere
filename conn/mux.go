package conn

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/hashicorp/yamux"
)

// MuxStream wraps *yamux.Stream to expose standard net.Conn semantics for both
// graceful half-close (CloseWrite) and immediate cancellation (Close).
//
// In hashicorp/yamux, Stream.Close() sends a FIN (local-close) while allowing
// reads to continue until the peer closes. Wrapping it lets JoinConn call
// CloseWrite() on clean EOF and lets Close() unblock stuck reads immediately
// via SetDeadline(time.Now()).
type MuxStream struct {
	*yamux.Stream
}

// WrapMuxStream wraps a yamux stream with half-close and immediate-close support.
func WrapMuxStream(s *yamux.Stream) net.Conn {
	return &MuxStream{Stream: s}
}

// CloseWrite performs a graceful half-close (sends yamux FIN while keeping
// reads open to drain in-flight responses).
func (m *MuxStream) CloseWrite() error {
	return m.Stream.Close()
}

// Close forcefully unblocks any pending Read/Write and closes the stream.
func (m *MuxStream) Close() error {
	_ = m.Stream.SetDeadline(time.Now())
	return m.Stream.Close()
}

const (
	// StreamTypeTCP opens a bidirectional TCP tunnel; header carries localAddr.
	StreamTypeTCP byte = 1
	// StreamTypeUDP opens a long-lived binary UDP datagram channel.
	StreamTypeUDP byte = 2
	// StreamTypeTCPCompressed opens a Snappy-compressed bidirectional TCP tunnel.
	StreamTypeTCPCompressed byte = 3

	// muxStreamWindowSize is the per-stream receive window (4MiB). The default
	// yamux 256KiB window caps single-stream throughput to ~20Mbps on a 100ms
	// RTT link; 4MiB raises the single-stream BDP ceiling to >320Mbps.
	muxStreamWindowSize = 4 << 20
)

var ErrInvalidStreamHeader = errors.New("invalid mux stream header")

// DefaultMuxConfig returns a yamux configuration tuned for high-BDP tunneling.
func DefaultMuxConfig() *yamux.Config {
	cfg := yamux.DefaultConfig()
	cfg.MaxStreamWindowSize = muxStreamWindowSize
	cfg.StreamOpenTimeout = 10 * time.Second
	cfg.StreamCloseTimeout = 30 * time.Second
	cfg.EnableKeepAlive = true
	cfg.KeepAliveInterval = 15 * time.Second
	cfg.ConnectionWriteTimeout = 15 * time.Second
	cfg.LogOutput = io.Discard
	return cfg
}

// WriteTCPStreamHeader writes [1B type=TCP][2B LE addrLen][localAddr] in one Write.
func WriteTCPStreamHeader(w io.Writer, localAddr string) error {
	return writeTCPStreamHeaderWithType(w, StreamTypeTCP, localAddr)
}

// WriteTCPCompressedStreamHeader writes [1B type=TCPCompressed][2B LE addrLen][localAddr] in one Write.
func WriteTCPCompressedStreamHeader(w io.Writer, localAddr string) error {
	return writeTCPStreamHeaderWithType(w, StreamTypeTCPCompressed, localAddr)
}

func writeTCPStreamHeaderWithType(w io.Writer, streamType byte, localAddr string) error {
	if len(localAddr) == 0 || len(localAddr) > 0xffff {
		return fmt.Errorf("%w: invalid localAddr length %d", ErrInvalidStreamHeader, len(localAddr))
	}
	var stackBuf [256]byte
	total := 3 + len(localAddr)
	var buf []byte
	if total <= len(stackBuf) {
		buf = stackBuf[:total]
	} else {
		buf = make([]byte, total)
	}
	buf[0] = streamType
	binary.LittleEndian.PutUint16(buf[1:3], uint16(len(localAddr)))
	copy(buf[3:], localAddr)
	return writeAll(w, buf)
}

// WriteUDPStreamHeader writes [1B type=UDP].
func WriteUDPStreamHeader(w io.Writer) error {
	return writeAll(w, []byte{StreamTypeUDP})
}

// ReadStreamHeader decodes the initial header of a yamux stream.
func ReadStreamHeader(r io.Reader) (streamType byte, localAddr string, err error) {
	var t [1]byte
	if _, err := io.ReadFull(r, t[:]); err != nil {
		return 0, "", err
	}
	switch t[0] {
	case StreamTypeTCP, StreamTypeTCPCompressed:
		var lenBuf [2]byte
		if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
			return 0, "", err
		}
		addrLen := int(binary.LittleEndian.Uint16(lenBuf[:]))
		if addrLen == 0 {
			return 0, "", fmt.Errorf("%w: empty localAddr", ErrInvalidStreamHeader)
		}
		var stackAddr [256]byte
		var addrBuf []byte
		if addrLen <= len(stackAddr) {
			addrBuf = stackAddr[:addrLen]
		} else {
			addrBuf = make([]byte, addrLen)
		}
		if _, err := io.ReadFull(r, addrBuf); err != nil {
			return 0, "", err
		}
		return t[0], string(addrBuf), nil
	case StreamTypeUDP:
		return StreamTypeUDP, "", nil
	default:
		return 0, "", fmt.Errorf("%w: unknown stream type %d", ErrInvalidStreamHeader, t[0])
	}
}

// WriteBinaryUDP encodes a UDP datagram without JSON or Base64 overhead:
// [4B LE sessionID][2B LE addrLen][localAddr][2B LE dataLen][data].
func WriteBinaryUDP(w io.Writer, sessionID uint32, localAddr string, data []byte) error {
	if len(localAddr) > 0xffff {
		return fmt.Errorf("%w: localAddr too long: %d", ErrInvalidStreamHeader, len(localAddr))
	}
	if len(data) > 0xffff {
		return fmt.Errorf("%w: udp datagram too large: %d", ErrFrameTooLarge, len(data))
	}
	total := 4 + 2 + len(localAddr) + 2 + len(data)
	var stackBuf [2048]byte
	var frame []byte
	if total <= len(stackBuf) {
		frame = stackBuf[:total]
	} else {
		frame = make([]byte, total)
	}
	binary.LittleEndian.PutUint32(frame[0:4], sessionID)
	binary.LittleEndian.PutUint16(frame[4:6], uint16(len(localAddr)))
	copy(frame[6:6+len(localAddr)], localAddr)
	off := 6 + len(localAddr)
	binary.LittleEndian.PutUint16(frame[off:off+2], uint16(len(data)))
	copy(frame[off+2:], data)
	return writeAll(w, frame)
}

// ReadBinaryUDP reads one binary UDP datagram from r into dstBuf (resizing if
// needed) and returns (sessionID, localAddr, payloadSlice, err).
func ReadBinaryUDP(r io.Reader, dstBuf []byte) (uint32, string, []byte, error) {
	var hdr [6]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, "", nil, err
	}
	sessionID := binary.LittleEndian.Uint32(hdr[0:4])
	addrLen := int(binary.LittleEndian.Uint16(hdr[4:6]))

	var stackAddr [256]byte
	var addrBuf []byte
	if addrLen <= len(stackAddr) {
		addrBuf = stackAddr[:addrLen]
	} else {
		addrBuf = make([]byte, addrLen)
	}
	if addrLen > 0 {
		if _, err := io.ReadFull(r, addrBuf); err != nil {
			return 0, "", nil, err
		}
	}

	var dataLenBuf [2]byte
	if _, err := io.ReadFull(r, dataLenBuf[:]); err != nil {
		return 0, "", nil, err
	}
	dataLen := int(binary.LittleEndian.Uint16(dataLenBuf[:]))
	var payload []byte
	if dataLen <= len(dstBuf) {
		payload = dstBuf[:dataLen]
	} else {
		payload = make([]byte, dataLen)
	}
	if dataLen > 0 {
		if _, err := io.ReadFull(r, payload); err != nil {
			return 0, "", nil, err
		}
	}
	return sessionID, string(addrBuf), payload, nil
}
