package authsig

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	HeaderKeyID     = "X-Anywhere-Key-Id"
	HeaderTimestamp = "X-Anywhere-Timestamp"
	HeaderNonce     = "X-Anywhere-Nonce"
	HeaderSignature = "X-Anywhere-Signature"

	keyPrefix = "ed25519:"

	// MaxClockSkew is the allowed timestamp drift between client and server.
	MaxClockSkew = 60 * time.Second
)

var (
	ErrMissingHeaders   = errors.New("missing signature headers")
	ErrInvalidTimestamp = errors.New("invalid or expired request timestamp")
	ErrReplayDetected   = errors.New("replayed request nonce")
	ErrInvalidSignature = errors.New("invalid request signature")
)

// GenerateKeyPair returns a fresh Ed25519 public/private keypair.
func GenerateKeyPair() (ed25519.PublicKey, ed25519.PrivateKey, error) {
	return ed25519.GenerateKey(rand.Reader)
}

// FormatPublicKey encodes a public key as "ed25519:<base64>".
func FormatPublicKey(pub ed25519.PublicKey) string {
	return keyPrefix + base64.StdEncoding.EncodeToString(pub)
}

// ParsePublicKey decodes an "ed25519:<base64>" (or raw base64) public key.
func ParsePublicKey(s string) (ed25519.PublicKey, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, keyPrefix)
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("decode public key: %w", err)
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("invalid ed25519 public key length: got %d, want %d", len(raw), ed25519.PublicKeySize)
	}
	return ed25519.PublicKey(raw), nil
}

// FormatPrivateKey encodes a private key seed as "ed25519:<base64>".
func FormatPrivateKey(priv ed25519.PrivateKey) string {
	return keyPrefix + base64.StdEncoding.EncodeToString(priv.Seed())
}

// ParsePrivateKey decodes an "ed25519:<base64>" seed (32 bytes) or full 64-byte key.
func ParsePrivateKey(s string) (ed25519.PrivateKey, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, keyPrefix)
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("decode private key: %w", err)
	}
	switch len(raw) {
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(raw), nil
	case ed25519.PrivateKeySize:
		return ed25519.PrivateKey(raw), nil
	default:
		return nil, fmt.Errorf("invalid ed25519 private key length: got %d", len(raw))
	}
}

// LoadPrivateKeyFile reads an Ed25519 private key from disk.
func LoadPrivateKeyFile(path string) (ed25519.PrivateKey, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read private key %q: %w", path, err)
	}
	return ParsePrivateKey(string(b))
}

// CanonicalPayload builds the exact byte string signed by Ed25519.
func CanonicalPayload(method, path, rawQuery, timestamp, nonce string, body []byte) []byte {
	bodySum := sha256.Sum256(body)
	var b strings.Builder
	b.Grow(len(method) + len(path) + len(rawQuery) + len(timestamp) + len(nonce) + 70)
	b.WriteString(strings.ToUpper(method))
	b.WriteByte('\n')
	b.WriteString(path)
	b.WriteByte('\n')
	b.WriteString(rawQuery)
	b.WriteByte('\n')
	b.WriteString(timestamp)
	b.WriteByte('\n')
	b.WriteString(nonce)
	b.WriteByte('\n')
	b.WriteString(hex.EncodeToString(bodySum[:]))
	return []byte(b.String())
}

// SignRequest attaches X-Anywhere-* Ed25519 signature headers to req.
func SignRequest(req *http.Request, body []byte, keyID string, priv ed25519.PrivateKey) error {
	return SignRequestAt(req, body, keyID, priv, time.Now())
}

// SignRequestAt signs req at an explicit timestamp (useful for deterministic tests).
func SignRequestAt(req *http.Request, body []byte, keyID string, priv ed25519.PrivateKey, now time.Time) error {
	if keyID == "" || len(priv) != ed25519.PrivateKeySize {
		return errors.New("keyID and valid Ed25519 private key are required")
	}
	nonceBytes := make([]byte, 16)
	if _, err := rand.Read(nonceBytes); err != nil {
		return fmt.Errorf("generate nonce: %w", err)
	}
	nonce := hex.EncodeToString(nonceBytes)
	ts := strconv.FormatInt(now.UTC().Unix(), 10)
	payload := CanonicalPayload(req.Method, req.URL.Path, req.URL.RawQuery, ts, nonce, body)
	sig := ed25519.Sign(priv, payload)

	req.Header.Set(HeaderKeyID, keyID)
	req.Header.Set(HeaderTimestamp, ts)
	req.Header.Set(HeaderNonce, nonce)
	req.Header.Set(HeaderSignature, base64.StdEncoding.EncodeToString(sig))
	return nil
}

// VerifyRequest validates timestamp skew, nonce uniqueness, and Ed25519 signature.
func VerifyRequest(pub ed25519.PublicKey, req *http.Request, body []byte, nonces *NonceCache, now time.Time) error {
	keyID := strings.TrimSpace(req.Header.Get(HeaderKeyID))
	tsStr := strings.TrimSpace(req.Header.Get(HeaderTimestamp))
	nonce := strings.TrimSpace(req.Header.Get(HeaderNonce))
	sigStr := strings.TrimSpace(req.Header.Get(HeaderSignature))
	if keyID == "" || tsStr == "" || nonce == "" || sigStr == "" {
		return ErrMissingHeaders
	}

	tsSec, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		return ErrInvalidTimestamp
	}
	delta := now.UTC().Sub(time.Unix(tsSec, 0).UTC())
	if delta < -MaxClockSkew || delta > MaxClockSkew {
		return ErrInvalidTimestamp
	}

	sig, err := base64.StdEncoding.DecodeString(sigStr)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return ErrInvalidSignature
	}

	payload := CanonicalPayload(req.Method, req.URL.Path, req.URL.RawQuery, tsStr, nonce, body)
	if !ed25519.Verify(pub, payload, sig) {
		return ErrInvalidSignature
	}

	if nonces != nil && !nonces.CheckAndRecord(keyID+":"+nonce, now) {
		return ErrReplayDetected
	}
	return nil
}

// NonceCache tracks recently seen request nonces to block replay attacks.
type NonceCache struct {
	mu      sync.Mutex
	entries map[string]time.Time
	ttl     time.Duration
}

// NewNonceCache creates a replay-protection cache with the given TTL.
func NewNonceCache(ttl time.Duration) *NonceCache {
	if ttl <= 0 {
		ttl = 2 * MaxClockSkew
	}
	return &NonceCache{
		entries: make(map[string]time.Time),
		ttl:     ttl,
	}
}

// CheckAndRecord returns false if key was already seen within TTL; otherwise
// records it and returns true.
func (c *NonceCache) CheckAndRecord(key string, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if exp, exists := c.entries[key]; exists && exp.After(now) {
		return false
	}
	if len(c.entries) > 4096 {
		for k, exp := range c.entries {
			if !exp.After(now) {
				delete(c.entries, k)
			}
		}
		if len(c.entries) > 16384 {
			c.entries = make(map[string]time.Time)
		}
	}
	c.entries[key] = now.Add(c.ttl)
	return true
}
