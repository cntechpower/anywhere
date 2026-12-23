// Package p2p implements lightweight, zero-dependency UDP hole punching and a
// built-in rendezvous coordinator for Anywhere. It allows peers behind cone NATs
// to exchange observed public UDP endpoints and punch direct paths without an
// external STUN server. Callers should always fall back to the relay path when
// HolePunch returns an error (for example under symmetric NAT).
package p2p

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
)

const (
	// Magic prefixes every Anywhere P2P UDP packet ("AWP2").
	Magic = "AWP2"

	// HeaderSize is 4B magic + 1B type + 2B payload length.
	HeaderSize = 7

	// MaxPayloadSize bounds UDP payload size to stay safely below fragmentation.
	MaxPayloadSize = 1400

	// RoleAgent and RoleVisitor identify the two sides of a rendezvous pairing.
	RoleAgent   byte = 1
	RoleVisitor byte = 2
)

// PacketType identifies a P2P UDP control or data frame.
type PacketType byte

const (
	TypeProbe      PacketType = 1 // Client -> Rendezvous: ask observed public addr
	TypeProbeReply PacketType = 2 // Rendezvous -> Client: observed public "ip:port"
	TypePairReq    PacketType = 3 // Peer -> Rendezvous: [1B role][1B tokenLen][token]
	TypePairReady  PacketType = 4 // Rendezvous -> Peer: [1B tokenLen][token][peerAddr]
	TypePunch      PacketType = 5 // Peer -> Peer: [1B tokenLen][token]
	TypePunchAck   PacketType = 6 // Peer -> Peer: [1B tokenLen][token]
	TypeData       PacketType = 7 // Peer -> Peer: arbitrary payload bytes
	TypeKeepAlive  PacketType = 8 // Peer -> Peer: keep NAT mapping open
)

var (
	ErrInvalidPacket = errors.New("invalid p2p packet")
	ErrPunchTimeout  = errors.New("p2p hole punch timed out")
)

// EncodeFrame encodes a P2P packet as [4B magic][1B type][2B BE len][payload].
func EncodeFrame(t PacketType, payload []byte) ([]byte, error) {
	if len(payload) > MaxPayloadSize {
		return nil, fmt.Errorf("%w: payload too large (%d)", ErrInvalidPacket, len(payload))
	}
	buf := make([]byte, HeaderSize+len(payload))
	copy(buf[0:4], Magic)
	buf[4] = byte(t)
	binary.BigEndian.PutUint16(buf[5:7], uint16(len(payload)))
	copy(buf[7:], payload)
	return buf, nil
}

// DecodeFrame validates the magic prefix and length and returns (type, payload).
func DecodeFrame(raw []byte) (PacketType, []byte, error) {
	if len(raw) < HeaderSize {
		return 0, nil, fmt.Errorf("%w: packet too short", ErrInvalidPacket)
	}
	if string(raw[0:4]) != Magic {
		return 0, nil, fmt.Errorf("%w: bad magic", ErrInvalidPacket)
	}
	t := PacketType(raw[4])
	n := int(binary.BigEndian.Uint16(raw[5:7]))
	if n > MaxPayloadSize || HeaderSize+n != len(raw) {
		return 0, nil, fmt.Errorf("%w: invalid payload length %d", ErrInvalidPacket, n)
	}
	return t, raw[HeaderSize:], nil
}

// EncodePairReq encodes [1B role][1B tokenLen][token].
func EncodePairReq(role byte, token string) ([]byte, error) {
	if len(token) == 0 || len(token) > 255 {
		return nil, fmt.Errorf("%w: invalid token length %d", ErrInvalidPacket, len(token))
	}
	payload := make([]byte, 2+len(token))
	payload[0] = role
	payload[1] = byte(len(token))
	copy(payload[2:], token)
	return EncodeFrame(TypePairReq, payload)
}

// DecodePairReq decodes a TypePairReq payload.
func DecodePairReq(payload []byte) (role byte, token string, err error) {
	if len(payload) < 3 {
		return 0, "", fmt.Errorf("%w: pair req too short", ErrInvalidPacket)
	}
	role = payload[0]
	tlen := int(payload[1])
	if role != RoleAgent && role != RoleVisitor {
		return 0, "", fmt.Errorf("%w: invalid role %d", ErrInvalidPacket, role)
	}
	if tlen == 0 || 2+tlen != len(payload) {
		return 0, "", fmt.Errorf("%w: bad pair req token length", ErrInvalidPacket)
	}
	return role, string(payload[2:]), nil
}

// EncodePairReady encodes [1B tokenLen][token][peerAddr].
func EncodePairReady(token string, peerAddr *net.UDPAddr) ([]byte, error) {
	if len(token) == 0 || len(token) > 255 || peerAddr == nil {
		return nil, fmt.Errorf("%w: invalid pair ready args", ErrInvalidPacket)
	}
	addrStr := peerAddr.String()
	payload := make([]byte, 1+len(token)+len(addrStr))
	payload[0] = byte(len(token))
	copy(payload[1:], token)
	copy(payload[1+len(token):], addrStr)
	return EncodeFrame(TypePairReady, payload)
}

// DecodePairReady decodes a TypePairReady payload.
func DecodePairReady(payload []byte) (token string, peerAddr *net.UDPAddr, err error) {
	if len(payload) < 2 {
		return "", nil, fmt.Errorf("%w: pair ready too short", ErrInvalidPacket)
	}
	tlen := int(payload[0])
	if tlen == 0 || 1+tlen >= len(payload) {
		return "", nil, fmt.Errorf("%w: bad pair ready token length", ErrInvalidPacket)
	}
	token = string(payload[1 : 1+tlen])
	addr, err := net.ResolveUDPAddr("udp", string(payload[1+tlen:]))
	if err != nil {
		return "", nil, fmt.Errorf("%w: bad peer addr: %v", ErrInvalidPacket, err)
	}
	return token, addr, nil
}
