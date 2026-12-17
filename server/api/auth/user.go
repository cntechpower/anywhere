package auth

import (
	"crypto/ed25519"
	"crypto/subtle"
	"sync"

	"github.com/pquerna/otp/totp"
	"golang.org/x/crypto/bcrypt"

	"github.com/cntechpower/anywhere/internal/log"
	"github.com/cntechpower/anywhere/model"
	"github.com/cntechpower/anywhere/pkg/authsig"
)

type parsedAPIKey struct {
	pub      ed25519.PublicKey
	userName string
	readOnly bool
}

// UserValidator authenticates users from the server configuration.
//
// Passwords can be stored either as a bcrypt hash (user_password_hash, the
// recommended form) or as plain text (user_password, legacy). Plain text
// passwords are still accepted so existing deployments keep working, but a
// warning is emitted at startup.
type UserValidator struct {
	mu          sync.RWMutex
	userPassMap map[string]*model.User
	apiTokens   []*model.APIToken
	apiKeys     map[string]*parsedAPIKey
	logHeader   *log.Header
	dummyHash   []byte
}

func NewUserValidator(users *model.UserConfig) *UserValidator {
	v := &UserValidator{
		userPassMap: make(map[string]*model.User),
		apiKeys:     make(map[string]*parsedAPIKey),
		logHeader:   log.NewHeader("UserValidator"),
	}
	// Used to keep the failure path roughly constant-time for unknown users.
	if h, err := bcrypt.GenerateFromPassword([]byte("anywhere-dummy-password"), bcrypt.DefaultCost); err == nil {
		v.dummyHash = h
	}
	v.Reload(users)
	return v
}

// Reload atomically replaces users, API tokens, and API keys from users.
func (v *UserValidator) Reload(users *model.UserConfig) {
	if v == nil {
		return
	}
	userPassMap := make(map[string]*model.User)
	var apiTokens []*model.APIToken
	apiKeys := make(map[string]*parsedAPIKey)

	if users != nil {
		for _, user := range users.Users {
			if user == nil || user.UserName == "" {
				continue
			}
			userPassMap[user.UserName] = user
			if user.UserPassHash == "" {
				log.Warnf(v.logHeader, "user %q uses a plain text password, please switch to user_password_hash", user.UserName)
			} else if user.UserPass != "" {
				log.Warnf(v.logHeader, "user %q defines both user_password and user_password_hash, the hash wins", user.UserName)
			}
		}
		for _, tok := range users.APITokens {
			if tok == nil || tok.Token == "" || tok.UserName == "" {
				continue
			}
			if _, exists := userPassMap[tok.UserName]; !exists {
				log.Warnf(v.logHeader, "api token %q references unknown user %q, ignoring", tok.Name, tok.UserName)
				continue
			}
			apiTokens = append(apiTokens, tok)
		}
		for _, k := range users.APIKeys {
			if k == nil || k.ID == "" || k.PublicKey == "" || k.UserName == "" {
				continue
			}
			if _, exists := userPassMap[k.UserName]; !exists {
				log.Warnf(v.logHeader, "api key %q references unknown user %q, ignoring", k.ID, k.UserName)
				continue
			}
			pub, err := authsig.ParsePublicKey(k.PublicKey)
			if err != nil {
				log.Warnf(v.logHeader, "api key %q has invalid public key: %v, ignoring", k.ID, err)
				continue
			}
			apiKeys[k.ID] = &parsedAPIKey{
				pub:      pub,
				userName: k.UserName,
				readOnly: k.ReadOnly,
			}
		}
	}

	v.mu.Lock()
	v.userPassMap = userPassMap
	v.apiTokens = apiTokens
	v.apiKeys = apiKeys
	v.mu.Unlock()
}

// LookupAPIKey returns the Ed25519 public key and bound user metadata for keyID.
func (v *UserValidator) LookupAPIKey(keyID string) (pub ed25519.PublicKey, userName string, readOnly bool, ok bool) {
	if v == nil || keyID == "" {
		return nil, "", false, false
	}
	v.mu.RLock()
	k, exists := v.apiKeys[keyID]
	v.mu.RUnlock()
	if !exists {
		return nil, "", false, false
	}
	return k.pub, k.userName, k.readOnly, true
}

// ValidateAPIToken checks a static bearer token in constant time and returns
// its bound username and read-only flag.
func (v *UserValidator) ValidateAPIToken(token string) (userName string, readOnly bool, ok bool) {
	if v == nil || token == "" {
		return "", false, false
	}
	v.mu.RLock()
	tokens := v.apiTokens
	v.mu.RUnlock()
	if len(tokens) == 0 {
		return "", false, false
	}
	tokenBytes := []byte(token)
	for _, t := range tokens {
		if subtle.ConstantTimeCompare([]byte(t.Token), tokenBytes) == 1 {
			userName = t.UserName
			readOnly = t.ReadOnly
			ok = true
		}
	}
	return userName, readOnly, ok
}

// ValidateUserPass checks the username/password pair. It never short-circuits
// before a bcrypt comparison so response time does not reveal whether a user
// exists.
func (v *UserValidator) ValidateUserPass(userName, password string) bool {
	v.mu.RLock()
	user, ok := v.userPassMap[userName]
	v.mu.RUnlock()
	if !ok {
		if v.dummyHash != nil {
			_ = bcrypt.CompareHashAndPassword(v.dummyHash, []byte(password))
		}
		return false
	}
	if user.UserPassHash != "" {
		return bcrypt.CompareHashAndPassword([]byte(user.UserPassHash), []byte(password)) == nil
	}
	if user.UserPass == "" || password == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(user.UserPass), []byte(password)) == 1
}

// ValidateOtp returns true when OTP is disabled for the user, otherwise it
// validates the TOTP code.
func (v *UserValidator) ValidateOtp(userName, otpCode string) bool {
	v.mu.RLock()
	user, ok := v.userPassMap[userName]
	v.mu.RUnlock()
	if !ok {
		return false
	}
	if !user.OtpEnable {
		return true
	}
	if otpCode == "" {
		return false
	}
	return totp.Validate(otpCode, user.OtpCode)
}

// IsAdmin reports whether userName is configured as an administrator.
func (v *UserValidator) IsAdmin(userName string) bool {
	if v == nil {
		return false
	}
	v.mu.RLock()
	user, ok := v.userPassMap[userName]
	v.mu.RUnlock()
	return ok && user.IsAdmin
}

// Authenticate validates both the password and (when enabled) the OTP code.
// Both factors are required; skipping the password is no longer possible.
func (v *UserValidator) Authenticate(userName, password, otpCode string) bool {
	if !v.ValidateUserPass(userName, password) {
		log.Infof(v.logHeader, "password validation for user %q failed", userName)
		return false
	}
	if !v.ValidateOtp(userName, otpCode) {
		log.Infof(v.logHeader, "otp validation for user %q failed", userName)
		return false
	}
	return true
}
