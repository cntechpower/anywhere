package handler

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"

	"github.com/cntechpower/anywhere/internal/log"
	"github.com/cntechpower/anywhere/internal/metrics"
	"github.com/cntechpower/anywhere/pkg/authsig"
)

const (
	loginMaxFailures    = 10
	loginFailureWindow  = 5 * time.Minute
	apiUnauthorizedCode = 401
)

type failureRecord struct {
	count int
	first time.Time
}

var loginFailures = struct {
	sync.Mutex
	m map[string]*failureRecord
}{m: make(map[string]*failureRecord)}

func allowLogin(ip string) bool {
	loginFailures.Lock()
	defer loginFailures.Unlock()
	r, ok := loginFailures.m[ip]
	if !ok {
		return true
	}
	if time.Since(r.first) > loginFailureWindow {
		delete(loginFailures.m, ip)
		return true
	}
	return r.count < loginMaxFailures
}

func recordLoginFailure(ip string) {
	loginFailures.Lock()
	defer loginFailures.Unlock()
	if len(loginFailures.m) > 10000 {
		// Bound the map under a distributed brute force attempt.
		loginFailures.m = make(map[string]*failureRecord)
	}
	r, ok := loginFailures.m[ip]
	if !ok || time.Since(r.first) > loginFailureWindow {
		loginFailures.m[ip] = &failureRecord{count: 1, first: time.Now()}
		return
	}
	r.count++
}

func clearLoginFailures(ip string) {
	loginFailures.Lock()
	defer loginFailures.Unlock()
	delete(loginFailures.m, ip)
}

// isAuthExempt lists the only paths that may be reached without a session.
func isAuthExempt(path string) bool {
	switch path {
	case "/user/login", "/user_login", "/user_logout",
		"/healthz", "/readyz", "/manifest.json", "/favicon.ico",
		"/logo192.png", "/logo512.png":
		return true
	}
	return strings.HasPrefix(path, "/static/") || strings.HasPrefix(path, "/assets/")
}

// SessionFilter requires either an Ed25519 signed request, a valid Bearer API
// token, or a valid session cookie. API calls get a JSON 401/403 so clients/CLI
// can react, while browser page requests are redirected to the login page.
func (a *API) SessionFilter(c *gin.Context) {
	h := log.NewHeader("sessionFilter")
	path := c.Request.URL.Path
	if isAuthExempt(path) {
		c.Next()
		return
	}

	if keyID := strings.TrimSpace(c.GetHeader(authsig.HeaderKeyID)); keyID != "" {
		pub, userName, readOnly, ok := a.users.LookupAPIKey(keyID)
		if !ok {
			metrics.AuthAttemptsTotal.WithLabelValues("ed25519", "fail").Inc()
			h.Warnf("unknown api key %q for %s from %s", keyID, path, c.RemoteIP())
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"code": apiUnauthorizedCode,
				"data": "unknown api key",
			})
			return
		}
		var body []byte
		if c.Request.Body != nil {
			var err error
			body, err = io.ReadAll(io.LimitReader(c.Request.Body, 4<<20))
			if err != nil {
				c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{
					"code": http.StatusBadRequest,
					"data": "failed to read request body",
				})
				return
			}
			c.Request.Body = io.NopCloser(bytes.NewReader(body))
		}
		if err := authsig.VerifyRequest(pub, c.Request, body, a.nonces, time.Now()); err != nil {
			metrics.AuthAttemptsTotal.WithLabelValues("ed25519", "fail").Inc()
			h.Warnf("ed25519 verify failed for key %q on %s from %s: %v", keyID, path, c.RemoteIP(), err)
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"code": apiUnauthorizedCode,
				"data": err.Error(),
			})
			return
		}
		if readOnly && c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead && c.Request.Method != http.MethodOptions {
			metrics.AuthAttemptsTotal.WithLabelValues("ed25519", "forbidden").Inc()
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"code": http.StatusForbidden,
				"data": "api key is read-only",
			})
			return
		}
		metrics.AuthAttemptsTotal.WithLabelValues("ed25519", "ok").Inc()
		c.Request = c.Request.WithContext(withAuthMeta(c.Request.Context(), userName, "ed25519", readOnly))
		c.Next()
		return
	}

	if authHeader := c.GetHeader("Authorization"); strings.HasPrefix(authHeader, "Bearer ") {
		rawToken := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
		userName, readOnly, ok := a.users.ValidateAPIToken(rawToken)
		if !ok {
			metrics.AuthAttemptsTotal.WithLabelValues("token", "fail").Inc()
			h.Warnf("invalid bearer token for %s from %s", path, c.RemoteIP())
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"code": apiUnauthorizedCode,
				"data": "invalid api token",
			})
			return
		}
		if readOnly && c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead && c.Request.Method != http.MethodOptions {
			metrics.AuthAttemptsTotal.WithLabelValues("token", "forbidden").Inc()
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"code": http.StatusForbidden,
				"data": "api token is read-only",
			})
			return
		}
		metrics.AuthAttemptsTotal.WithLabelValues("token", "ok").Inc()
		c.Request = c.Request.WithContext(withAuthMeta(c.Request.Context(), userName, "token", readOnly))
		c.Next()
		return
	}

	session := sessions.Default(c)
	tokenString, _ := session.Get("auth").(string)
	userName, ok := a.jwt.ParseUser(tokenString)
	if !ok {
		h.Warnf("unauthorized request to %s from %s", path, c.RemoteIP())
		if strings.HasPrefix(path, "/api/") {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"code": apiUnauthorizedCode,
				"data": "session expired, please login again",
			})
			return
		}
		redirectToLogin(c)
		return
	}
	c.Request = c.Request.WithContext(withAuthMeta(c.Request.Context(), userName, "session", false))
	c.Next()
}

// WhoAmI reports the authenticated user, role, and token scope for CLI/UI clients.
func (a *API) WhoAmI(c *gin.Context) {
	userName, authType, readOnly := authMetaFromRequest(c.Request)
	isAdmin := userName == "" || (a.users != nil && a.users.IsAdmin(userName))
	c.JSON(http.StatusOK, gin.H{
		"user_name": userName,
		"is_admin":  isAdmin,
		"read_only": readOnly,
		"auth_type": authType,
	})
}

// UserLogin authenticates username + password and, when enabled for the user,
// a TOTP code. Both factors are mandatory.
func (a *API) UserLogin(c *gin.Context) {
	ip := c.RemoteIP()
	if !allowLogin(ip) {
		metrics.AuthAttemptsTotal.WithLabelValues("cookie", "rate_limited").Inc()
		c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
			"code": http.StatusTooManyRequests,
			"data": "too many login attempts, please retry later",
		})
		return
	}

	userName := strings.TrimSpace(c.PostForm("username"))
	password := c.PostForm("password")
	otpCode := c.PostForm("otpcode")
	if userName == "" || password == "" {
		c.AbortWithStatusJSON(http.StatusBadRequest, RespUserPassIsRequired)
		return
	}

	if !a.users.Authenticate(userName, password, otpCode) {
		metrics.AuthAttemptsTotal.WithLabelValues("cookie", "fail").Inc()
		recordLoginFailure(ip)
		c.AbortWithStatusJSON(http.StatusUnauthorized, RespUserPassWrong)
		return
	}
	clearLoginFailures(ip)
	metrics.AuthAttemptsTotal.WithLabelValues("cookie", "ok").Inc()

	token, err := a.jwt.Generate(userName)
	if err != nil {
		c.AbortWithStatus(http.StatusInternalServerError)
		return
	}
	session := sessions.Default(c)
	session.Set("auth", token)
	if err := session.Save(); err != nil {
		log.NewHeader("UserLogin").Errorf("save session error: %v", err)
		c.AbortWithStatus(http.StatusInternalServerError)
		return
	}
	c.JSON(http.StatusOK, RespUserLoginSuccess)
}

// UserLogout clears the session cookie.
func (a *API) UserLogout(c *gin.Context) {
	session := sessions.Default(c)
	session.Clear()
	if err := session.Save(); err != nil {
		log.NewHeader("UserLogout").Errorf("save session error: %v", err)
	}
	c.JSON(http.StatusOK, gin.H{"code": http.StatusOK, "data": "logout success"})
}
