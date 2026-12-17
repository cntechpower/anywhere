package auth

import (
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/pquerna/otp/totp"
	"golang.org/x/crypto/bcrypt"

	"github.com/cntechpower/anywhere/model"
)

const testOtpSecret = "ZKQVBFY55NJGGWBV5F6CU5CEK2YAWIB6"

func newTestValidator(t *testing.T) *UserValidator {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte("s3cret"), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	return NewUserValidator(&model.UserConfig{Users: []*model.User{
		{
			UserName:  "plain",
			UserPass:  "plain-pass",
			OtpEnable: false,
		},
		{
			UserName:     "otp",
			UserPassHash: string(hash),
			OtpEnable:    true,
			OtpCode:      testOtpSecret,
		},
		{
			UserName:  "nopass",
			OtpEnable: false,
		},
	}})
}

// TestAuthenticateRequiresPassword is the regression test for the login
// bypass: previously only the OTP code was checked, so any password (or none)
// granted a session when OTP was disabled.
func TestAuthenticateRequiresPassword(t *testing.T) {
	v := newTestValidator(t)

	if v.Authenticate("plain", "", "") {
		t.Fatal("empty password must not authenticate")
	}
	if v.Authenticate("plain", "wrong", "") {
		t.Fatal("wrong password must not authenticate")
	}
	if !v.Authenticate("plain", "plain-pass", "") {
		t.Fatal("correct password with OTP disabled must authenticate")
	}
	if v.Authenticate("nopass", "", "") {
		t.Fatal("user without password must never authenticate")
	}
	if v.Authenticate("unknown", "plain-pass", "") {
		t.Fatal("unknown user must not authenticate")
	}
}

func TestAuthenticateWithOtp(t *testing.T) {
	v := newTestValidator(t)
	code, err := totp.GenerateCode(testOtpSecret, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	if !v.Authenticate("otp", "s3cret", code) {
		t.Fatal("expected password + valid otp to authenticate")
	}
	if v.Authenticate("otp", "s3cret", "") {
		t.Fatal("missing otp must not authenticate when enabled")
	}
	if v.Authenticate("otp", "s3cret", "000000") {
		t.Fatal("wrong otp must not authenticate")
	}
	if v.Authenticate("otp", "wrong", code) {
		t.Fatal("wrong password must not authenticate even with valid otp")
	}
}

func TestValidateUserPassConstantTime(t *testing.T) {
	v := newTestValidator(t)
	if !v.ValidateUserPass("plain", "plain-pass") {
		t.Fatal("expected legacy plaintext password to validate")
	}
	if v.ValidateUserPass("plain", "plain-pas") {
		t.Fatal("prefix password must not validate")
	}
	if !v.ValidateUserPass("otp", "s3cret") {
		t.Fatal("expected bcrypt password to validate")
	}
}

func newTestJwtValidator(t *testing.T) *JwtValidator {
	t.Helper()
	v, err := NewJwtValidator([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestJwtRoundTrip(t *testing.T) {
	v := newTestJwtValidator(t)
	token, err := v.Generate("alice")
	if err != nil {
		t.Fatal(err)
	}
	if !v.Validate("alice", token) {
		t.Fatal("expected token to validate")
	}
	if v.Validate("bob", token) {
		t.Fatal("token must not validate for another user")
	}
}

func TestJwtRejectsForgedSignature(t *testing.T) {
	v := newTestJwtValidator(t)
	forged, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"user": "alice",
		"exp":  time.Now().Add(time.Hour).Unix(),
	}).SignedString([]byte("a-different-secret-key-1234"))
	if err != nil {
		t.Fatal(err)
	}
	if v.Validate("alice", forged) {
		t.Fatal("token signed with a different key must be rejected")
	}
}

func TestJwtRejectsExpiredToken(t *testing.T) {
	v := newTestJwtValidator(t)
	expired, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"user": "alice",
		"exp":  time.Now().Add(-time.Hour).Unix(),
	}).SignedString([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	if v.Validate("alice", expired) {
		t.Fatal("expired token must be rejected")
	}
}

func TestJwtRejectsAlgorithmConfusion(t *testing.T) {
	v := newTestJwtValidator(t)
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS384, jwt.MapClaims{
		"user": "alice",
		"exp":  time.Now().Add(time.Hour).Unix(),
	}).SignedString([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	if v.Validate("alice", token) {
		t.Fatal("only HS256 must be accepted")
	}
}

func TestJwtSecretTooShort(t *testing.T) {
	if _, err := NewJwtValidator([]byte("short")); err == nil {
		t.Fatal("expected error for short secret")
	}
}

func TestValidateAPIToken(t *testing.T) {
	v := NewUserValidator(&model.UserConfig{
		Users: []*model.User{
			{UserName: "admin", UserPass: "pass", IsAdmin: true},
			{UserName: "alice", UserPass: "pass", IsAdmin: false},
		},
		APITokens: []*model.APIToken{
			{Name: "rw", Token: "tok-admin-rw", UserName: "admin", ReadOnly: false},
			{Name: "ro", Token: "tok-alice-ro", UserName: "alice", ReadOnly: true},
			{Name: "ghost", Token: "tok-ghost", UserName: "unknown", ReadOnly: false},
		},
	})

	u, ro, ok := v.ValidateAPIToken("tok-admin-rw")
	if !ok || u != "admin" || ro {
		t.Fatalf("got (%q, %v, %v), want (admin, false, true)", u, ro, ok)
	}
	u, ro, ok = v.ValidateAPIToken("tok-alice-ro")
	if !ok || u != "alice" || !ro {
		t.Fatalf("got (%q, %v, %v), want (alice, true, true)", u, ro, ok)
	}
	if _, _, ok := v.ValidateAPIToken("tok-ghost"); ok {
		t.Fatal("token referencing unknown user must be ignored")
	}
	if _, _, ok := v.ValidateAPIToken("wrong"); ok {
		t.Fatal("invalid token must be rejected")
	}
}

func TestUserValidatorReload(t *testing.T) {
	v := NewUserValidator(&model.UserConfig{
		Users: []*model.User{{UserName: "admin", UserPass: "old", IsAdmin: true}},
		APITokens: []*model.APIToken{
			{Name: "t1", Token: "tok-1", UserName: "admin"},
		},
	})
	if !v.ValidateUserPass("admin", "old") {
		t.Fatal("expected old password to succeed")
	}
	v.Reload(&model.UserConfig{
		Users: []*model.User{{UserName: "admin", UserPass: "new", IsAdmin: true}},
		APITokens: []*model.APIToken{
			{Name: "t2", Token: "tok-2", UserName: "admin", ReadOnly: true},
		},
	})
	if v.ValidateUserPass("admin", "old") {
		t.Fatal("expected old password to fail after reload")
	}
	if !v.ValidateUserPass("admin", "new") {
		t.Fatal("expected new password to succeed after reload")
	}
	if _, _, ok := v.ValidateAPIToken("tok-1"); ok {
		t.Fatal("expected old token to be removed after reload")
	}
	u, ro, ok := v.ValidateAPIToken("tok-2")
	if !ok || u != "admin" || !ro {
		t.Fatalf("expected reloaded token, got (%q, %v, %v)", u, ro, ok)
	}
}
