package authsig

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestKeyFormatRoundTrip(t *testing.T) {
	pub, priv, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	gotPub, err := ParsePublicKey(FormatPublicKey(pub))
	if err != nil {
		t.Fatalf("ParsePublicKey: %v", err)
	}
	if !pub.Equal(gotPub) {
		t.Fatal("public key mismatch after round-trip")
	}
	gotPriv, err := ParsePrivateKey(FormatPrivateKey(priv))
	if err != nil {
		t.Fatalf("ParsePrivateKey: %v", err)
	}
	if !priv.Equal(gotPriv) {
		t.Fatal("private key mismatch after round-trip")
	}
}

func TestSignVerifyTamperAndReplay(t *testing.T) {
	pub, priv, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	body := []byte("user_name=admin&zone_name=z1&remote_port=8080")
	req := httptest.NewRequest(http.MethodPost, "http://example.com/api/v1/proxy/add?foo=bar", nil)
	if err := SignRequestAt(req, body, "k1", priv, now); err != nil {
		t.Fatalf("SignRequestAt: %v", err)
	}

	nonces := NewNonceCache(2 * MaxClockSkew)
	if err := VerifyRequest(pub, req, body, nonces, now); err != nil {
		t.Fatalf("VerifyRequest valid request: %v", err)
	}

	// Replaying the exact same request must be rejected.
	if err := VerifyRequest(pub, req, body, nonces, now.Add(time.Second)); !errors.Is(err, ErrReplayDetected) {
		t.Fatalf("expected ErrReplayDetected, got %v", err)
	}

	// Tampering with body must fail signature verification.
	if err := VerifyRequest(pub, req, []byte("user_name=admin&zone_name=z1&remote_port=9999"), NewNonceCache(0), now); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature on tampered body, got %v", err)
	}

	// Expired timestamp must fail.
	if err := VerifyRequest(pub, req, body, NewNonceCache(0), now.Add(MaxClockSkew+5*time.Second)); !errors.Is(err, ErrInvalidTimestamp) {
		t.Fatalf("expected ErrInvalidTimestamp, got %v", err)
	}
}
