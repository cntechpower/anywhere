package p2p

import (
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/chacha20poly1305"
)

const (
	// streamHeaderSize is [1B kind][4B seq][4B ack].
	streamHeaderSize = 9
	// streamMaxChunk keeps encrypted UDP frames safely below Ethernet MTU.
	streamMaxChunk = 1200
	// streamWindow bounds unacknowledged in-flight packets per direction.
	streamWindow     = 32
	streamRetransmit = 60 * time.Millisecond
	streamKeepAlive  = 5 * time.Second
	streamIdleLimit  = 60 * time.Second
)

const (
	kindData      byte = 1
	kindAck       byte = 2
	kindFin       byte = 3
	kindKeepAlive byte = 4
)

var (
	ErrBadKeySize = errors.New("p2p session key must be 32 bytes")
)

type unackedPacket struct {
	seq      uint32
	kind     byte
	payload  []byte
	sentAt   time.Time
	wireData []byte
}

// SecureStream implements a reliable, ordered, ChaCha20-Poly1305 AEAD-encrypted
// net.Conn on top of a punched UDP socket.
//
// Security properties:
//   - Every packet is encrypted and authenticated with the ephemeral 32-byte
//     session key using a directional counter nonce ([roleByte][8B seq/nonce]).
//   - Unauthenticated or tampered packets are silently dropped.
//   - Peer IP migration is allowed *only* after AEAD verification succeeds, so
//     forged source IPs cannot hijack the stream while real mobile/NAT changes
//     keep working seamlessly.
type SecureStream struct {
	conn *net.UDPConn
	aead cipher.AEAD

	txDir byte // 1 for agent->visitor, 2 for visitor->agent
	rxDir byte

	peerMu sync.RWMutex
	peer   *net.UDPAddr

	// Sender state
	sendMu   sync.Mutex
	nextSeq  uint32
	txNonce  uint64
	unacked  map[uint32]*unackedPacket
	sendCond *sync.Cond

	// Receiver state
	recvMu   sync.Mutex
	expSeq   uint32
	ooo      map[uint32][]byte
	finSeq   *uint32
	readBuf  []byte
	readCond *sync.Cond
	rxEOF    bool

	// Lifecycle / deadlines
	closeOnce sync.Once
	closedCh  chan struct{}
	txClosed  bool
	readDL     time.Time
	writeDL    time.Time
	dlMu       sync.RWMutex
	lastActive atomic.Int64
}

// NewSecureStream creates a SecureStream over an already-punched UDP socket.
// key must be exactly 32 bytes; role must be RoleAgent or RoleVisitor.
func NewSecureStream(conn *net.UDPConn, peer *net.UDPAddr, key []byte, role byte) (*SecureStream, error) {
	if len(key) != chacha20poly1305.KeySize {
		return nil, ErrBadKeySize
	}
	aead, err := chacha20poly1305.New(key)
	if err != nil {
		return nil, fmt.Errorf("init chacha20poly1305: %w", err)
	}
	txDir, rxDir := RoleAgent, RoleVisitor
	if role == RoleVisitor {
		txDir, rxDir = RoleVisitor, RoleAgent
	}
	s := &SecureStream{
		conn:     conn,
		aead:     aead,
		txDir:    txDir,
		rxDir:    rxDir,
		peer:     copyUDPAddr(peer),
		nextSeq:  1,
		expSeq:   1,
		unacked:  make(map[uint32]*unackedPacket),
		ooo:      make(map[uint32][]byte),
		closedCh: make(chan struct{}),
	}
	s.lastActive.Store(time.Now().UnixNano())
	s.sendCond = sync.NewCond(&s.sendMu)
	s.readCond = sync.NewCond(&s.recvMu)
	go s.readLoop()
	go s.timerLoop()
	return s, nil
}

func copyUDPAddr(a *net.UDPAddr) *net.UDPAddr {
	if a == nil {
		return nil
	}
	return &net.UDPAddr{IP: append([]byte(nil), a.IP...), Port: a.Port, Zone: a.Zone}
}

func (s *SecureStream) isClosed() bool {
	select {
	case <-s.closedCh:
		return true
	default:
		return false
	}
}

func (s *SecureStream) sealPacket(kind byte, seq, ack uint32, payload []byte) []byte {
	// Caller holds sendMu for txNonce uniqueness.
	s.txNonce++
	nonce := make([]byte, chacha20poly1305.NonceSize)
	nonce[0] = s.txDir
	binary.BigEndian.PutUint64(nonce[4:12], s.txNonce)

	var plainBuf [streamHeaderSize + streamMaxChunk]byte
	if len(payload) > streamMaxChunk {
		payload = payload[:streamMaxChunk]
	}
	plain := plainBuf[:streamHeaderSize+len(payload)]
	plain[0] = kind
	binary.BigEndian.PutUint32(plain[1:5], seq)
	binary.BigEndian.PutUint32(plain[5:9], ack)
	copy(plain[streamHeaderSize:], payload)

	ct := s.aead.Seal(nil, nonce, plain, nil)
	inner := make([]byte, len(nonce)+len(ct))
	copy(inner[:len(nonce)], nonce)
	copy(inner[len(nonce):], ct)

	wire, _ := EncodeFrame(TypeData, inner)
	return wire
}

func (s *SecureStream) openPacket(inner []byte) (kind byte, seq, ack uint32, payload []byte, ok bool) {
	if len(inner) < chacha20poly1305.NonceSize+s.aead.Overhead()+streamHeaderSize {
		return 0, 0, 0, nil, false
	}
	nonce := inner[:chacha20poly1305.NonceSize]
	if nonce[0] != s.rxDir {
		return 0, 0, 0, nil, false
	}
	plain, err := s.aead.Open(nil, nonce, inner[chacha20poly1305.NonceSize:], nil)
	if err != nil || len(plain) < streamHeaderSize {
		return 0, 0, 0, nil, false
	}
	return plain[0], binary.BigEndian.Uint32(plain[1:5]), binary.BigEndian.Uint32(plain[5:9]), plain[streamHeaderSize:], true
}

func (s *SecureStream) currentPeer() *net.UDPAddr {
	s.peerMu.RLock()
	defer s.peerMu.RUnlock()
	return s.peer
}

func (s *SecureStream) sendControl(kind byte, ack uint32) {
	s.sendMu.Lock()
	wire := s.sealPacket(kind, 0, ack, nil)
	s.sendMu.Unlock()
	if peer := s.currentPeer(); peer != nil {
		_, _ = s.conn.WriteToUDP(wire, peer)
	}
}

func (s *SecureStream) readLoop() {
	buf := make([]byte, HeaderSize+MaxPayloadSize)
	for {
		if s.isClosed() {
			return
		}
		_ = s.conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		n, remote, err := s.conn.ReadFromUDP(buf)
		if err != nil {
			if s.isClosed() {
				return
			}
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			s.forceClose()
			return
		}
		t, inner, err := DecodeFrame(buf[:n])
		if err != nil || t != TypeData {
			continue
		}
		kind, seq, ack, payload, ok := s.openPacket(inner)
		if !ok {
			// Invalid tag, forged IP, or wrong direction -> drop silently.
			continue
		}
		// AEAD succeeded: allow seamless peer IP migration.
		s.lastActive.Store(time.Now().UnixNano())
		s.peerMu.Lock()
		s.peer = copyUDPAddr(remote)
		s.peerMu.Unlock()

		// Process cumulative ACK first.
		if ack > 0 {
			s.sendMu.Lock()
			removed := false
			for k := range s.unacked {
				if k <= ack {
					delete(s.unacked, k)
					removed = true
				}
			}
			if removed {
				s.sendCond.Broadcast()
			}
			s.sendMu.Unlock()
		}

		switch kind {
		case kindData:
			if seq == 0 {
				continue
			}
			s.recvMu.Lock()
			if seq >= s.expSeq {
				if seq == s.expSeq {
					s.readBuf = append(s.readBuf, payload...)
					s.expSeq++
					for {
						if nxt, found := s.ooo[s.expSeq]; found {
							s.readBuf = append(s.readBuf, nxt...)
							delete(s.ooo, s.expSeq)
							s.expSeq++
							continue
						}
						break
					}
					if s.finSeq != nil && s.expSeq >= *s.finSeq {
						s.rxEOF = true
					}
					s.readCond.Broadcast()
				} else if _, exists := s.ooo[seq]; !exists {
					cp := make([]byte, len(payload))
					copy(cp, payload)
					s.ooo[seq] = cp
				}
			}
			ackNum := s.expSeq - 1
			s.recvMu.Unlock()
			s.sendControl(kindAck, ackNum)
		case kindFin:
			if seq == 0 {
				continue
			}
			s.recvMu.Lock()
			if s.finSeq == nil || seq < *s.finSeq {
				fs := seq
				s.finSeq = &fs
			}
			if s.expSeq >= *s.finSeq {
				s.rxEOF = true
				s.readCond.Broadcast()
			}
			ackNum := s.expSeq - 1
			if s.rxEOF && seq > ackNum {
				ackNum = seq
			}
			s.recvMu.Unlock()
			s.sendControl(kindAck, ackNum)
		case kindAck, kindKeepAlive:
			// Already handled cumulative ACK and peer migration above.
		}
	}
}

func (s *SecureStream) timerLoop() {
	retransTicker := time.NewTicker(30 * time.Millisecond)
	kaTicker := time.NewTicker(streamKeepAlive)
	defer retransTicker.Stop()
	defer kaTicker.Stop()

	for {
		select {
		case <-s.closedCh:
			return
		case <-retransTicker.C:
			now := time.Now()
			var resend [][]byte
			s.sendMu.Lock()
			for _, p := range s.unacked {
				if now.Sub(p.sentAt) >= streamRetransmit {
					p.sentAt = now
					resend = append(resend, p.wireData)
				}
			}
			s.sendMu.Unlock()
			if peer := s.currentPeer(); peer != nil {
				for _, w := range resend {
					_, _ = s.conn.WriteToUDP(w, peer)
				}
			}
		case <-kaTicker.C:
			if time.Since(time.Unix(0, s.lastActive.Load())) > streamIdleLimit {
				s.forceClose()
				return
			}
			s.sendControl(kindKeepAlive, 0)
		}
	}
}

func (s *SecureStream) Read(p []byte) (int, error) {
	s.recvMu.Lock()
	defer s.recvMu.Unlock()
	for len(s.readBuf) == 0 {
		if s.rxEOF {
			return 0, io.EOF
		}
		if s.isClosed() {
			return 0, net.ErrClosed
		}
		s.dlMu.RLock()
		dl := s.readDL
		s.dlMu.RUnlock()
		if !dl.IsZero() && time.Now().After(dl) {
			return 0, errTimeout{}
		}
		s.readCond.Wait()
	}
	n := copy(p, s.readBuf)
	s.readBuf = s.readBuf[n:]
	return n, nil
}

func (s *SecureStream) Write(p []byte) (int, error) {
	total := 0
	for len(p) > 0 {
		chunk := p
		if len(chunk) > streamMaxChunk {
			chunk = p[:streamMaxChunk]
		}
		s.sendMu.Lock()
		for len(s.unacked) >= streamWindow && !s.isClosed() && !s.txClosed {
			s.sendCond.Wait()
		}
		if s.isClosed() || s.txClosed {
			s.sendMu.Unlock()
			return total, net.ErrClosed
		}
		seq := s.nextSeq
		s.nextSeq++
		s.recvMu.Lock()
		ackNum := s.expSeq - 1
		s.recvMu.Unlock()

		wire := s.sealPacket(kindData, seq, ackNum, chunk)
		cp := make([]byte, len(chunk))
		copy(cp, chunk)
		s.unacked[seq] = &unackedPacket{
			seq:      seq,
			kind:     kindData,
			payload:  cp,
			sentAt:   time.Now(),
			wireData: wire,
		}
		s.sendMu.Unlock()

		if peer := s.currentPeer(); peer != nil {
			if _, err := s.conn.WriteToUDP(wire, peer); err != nil {
				return total, err
			}
		}
		total += len(chunk)
		p = p[len(chunk):]
	}
	return total, nil
}

// CloseWrite sends a reliable FIN so the peer sees clean EOF after draining.
func (s *SecureStream) CloseWrite() error {
	s.sendMu.Lock()
	if s.txClosed || s.isClosed() {
		s.sendMu.Unlock()
		return nil
	}
	s.txClosed = true
	seq := s.nextSeq
	s.nextSeq++
	s.recvMu.Lock()
	ackNum := s.expSeq - 1
	s.recvMu.Unlock()
	wire := s.sealPacket(kindFin, seq, ackNum, nil)
	s.unacked[seq] = &unackedPacket{
		seq:      seq,
		kind:     kindFin,
		sentAt:   time.Now(),
		wireData: wire,
	}
	s.sendMu.Unlock()

	if peer := s.currentPeer(); peer != nil {
		_, _ = s.conn.WriteToUDP(wire, peer)
	}
	return nil
}

func (s *SecureStream) forceClose() {
	s.closeOnce.Do(func() {
		close(s.closedCh)
		_ = s.conn.Close()
		s.sendMu.Lock()
		s.sendCond.Broadcast()
		s.sendMu.Unlock()
		s.recvMu.Lock()
		s.rxEOF = true
		s.readCond.Broadcast()
		s.recvMu.Unlock()
	})
}

func (s *SecureStream) Close() error {
	_ = s.CloseWrite()
	// Give in-flight FIN a brief moment to flush on normal close.
	time.Sleep(10 * time.Millisecond)
	s.forceClose()
	return nil
}

func (s *SecureStream) LocalAddr() net.Addr  { return s.conn.LocalAddr() }
func (s *SecureStream) RemoteAddr() net.Addr { return s.currentPeer() }

func (s *SecureStream) SetDeadline(t time.Time) error {
	_ = s.SetReadDeadline(t)
	return s.SetWriteDeadline(t)
}

func (s *SecureStream) SetReadDeadline(t time.Time) error {
	s.dlMu.Lock()
	s.readDL = t
	s.dlMu.Unlock()
	s.recvMu.Lock()
	s.readCond.Broadcast()
	s.recvMu.Unlock()
	return nil
}

func (s *SecureStream) SetWriteDeadline(t time.Time) error {
	s.dlMu.Lock()
	s.writeDL = t
	s.dlMu.Unlock()
	return nil
}

type errTimeout struct{}

func (errTimeout) Error() string   { return "i/o timeout" }
func (errTimeout) Timeout() bool   { return true }
func (errTimeout) Temporary() bool { return true }
