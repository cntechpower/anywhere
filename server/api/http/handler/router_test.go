package handler

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/cntechpower/anywhere/dao"
	"github.com/cntechpower/anywhere/model"
	"github.com/cntechpower/anywhere/pkg/authsig"
	"github.com/cntechpower/anywhere/server/api/auth"
	"github.com/cntechpower/anywhere/server/server"
)

func TestMain(m *testing.M) {
	_ = os.Setenv("ANYWHERE_DB_DSN", "file::memory:?cache=shared")
	dao.Init(model.GetPersistModels())
	code := m.Run()
	dao.Close()
	os.Exit(code)
}

func newTestAPI(t *testing.T) *API {
	t.Helper()
	users := &model.UserConfig{Users: []*model.User{{UserName: "admin", UserPass: "admin"}}}
	s, err := server.New("test-server", 1111, users, 0)
	if err != nil {
		t.Fatal(err)
	}
	jwt, err := auth.NewJwtValidator([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	return New(s, auth.NewUserValidator(users), jwt)
}

// TestNewRESTHandlerWiresOperations guards the dependency injected Swagger
// wiring: every generated operation must be registered before api.Serve runs.
func TestNewRESTHandlerWiresOperations(t *testing.T) {
	h := newTestAPI(t)
	restHandler, err := NewRESTHandler(h)
	if err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{"/v1/summary", "/api/v1/summary"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		restHandler.ServeHTTP(rec, req)
		if rec.Code == http.StatusOK {
			var body map[string]interface{}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("summary response is not json: %v", err)
			}
			return
		}
	}
	t.Fatalf("summary endpoint was not routed")
}

func TestMultiUserScoping(t *testing.T) {
	users := &model.UserConfig{Users: []*model.User{
		{UserName: "admin", UserPass: "admin", IsAdmin: true},
		{UserName: "alice", UserPass: "alice-pass", IsAdmin: false},
		{UserName: "bob", UserPass: "bob-pass", IsAdmin: false},
	}}
	s, err := server.New("test-server", 1111, users, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Shutdown(context.Background()) })

	c1, p1 := net.Pipe()
	c2, p2 := net.Pipe()
	defer p1.Close()
	defer p2.Close()
	s.RegisterAgent("alice", "z-alice", "agent-a", c1)
	s.RegisterAgent("bob", "z-bob", "agent-b", c2)

	lnA, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	portA := lnA.Addr().(*net.TCPAddr).Port
	_ = lnA.Close()
	lnB, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	portB := lnB.Addr().(*net.TCPAddr).Port
	_ = lnB.Close()

	if err := s.AddProxyConfig("alice", "z-alice", portA, "127.0.0.1:8080", false, "", model.ListenTypeTCP); err != nil {
		t.Fatal(err)
	}
	if err := s.AddProxyConfig("bob", "z-bob", portB, "127.0.0.1:8081", false, "", model.ListenTypeTCP); err != nil {
		t.Fatal(err)
	}

	jwt, err := auth.NewJwtValidator([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	h := New(s, auth.NewUserValidator(users), jwt)
	restHandler, err := NewRESTHandler(h)
	if err != nil {
		t.Fatal(err)
	}

	// Alice only sees her own proxy config.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/proxy/list", nil)
	req = req.WithContext(withAuthUser(req.Context(), "alice"))
	rec := httptest.NewRecorder()
	restHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("alice proxy list status = %d, want 200", rec.Code)
	}
	var list []map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0]["user_name"] != "alice" {
		t.Fatalf("alice saw unexpected configs: %+v", list)
	}

	// Alice cannot add a proxy config for Bob.
	addReq := httptest.NewRequest(http.MethodPost, "/api/v1/proxy/add",
		strings.NewReader("user_name=bob&zone_name=z-bob&remote_port=9090&local_addr=127.0.0.1:9090&white_list_enable=false"))
	addReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	addReq = addReq.WithContext(withAuthUser(addReq.Context(), "alice"))
	addRec := httptest.NewRecorder()
	restHandler.ServeHTTP(addRec, addReq)
	if addRec.Code != http.StatusForbidden {
		t.Fatalf("cross-user proxy add status = %d, want 403", addRec.Code)
	}

	// Admin sees both Alice and Bob.
	adminReq := httptest.NewRequest(http.MethodGet, "/api/v1/proxy/list", nil)
	adminReq = adminReq.WithContext(withAuthUser(adminReq.Context(), "admin"))
	adminRec := httptest.NewRecorder()
	restHandler.ServeHTTP(adminRec, adminReq)
	if adminRec.Code != http.StatusOK {
		t.Fatalf("admin proxy list status = %d, want 200", adminRec.Code)
	}
	var adminList []map[string]interface{}
	if err := json.Unmarshal(adminRec.Body.Bytes(), &adminList); err != nil {
		t.Fatal(err)
	}
	if len(adminList) != 2 {
		t.Fatalf("admin saw %d configs, want 2", len(adminList))
	}
}

func TestLoginRateLimitIgnoresSpoofedXFF(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := newTestAPI(t)
	r := gin.New()
	_ = r.SetTrustedProxies(nil)
	r.POST("/user_login", h.UserLogin)

	loginFailures.Lock()
	loginFailures.m = make(map[string]*failureRecord)
	loginFailures.Unlock()

	for i := 0; i < loginMaxFailures; i++ {
		req := httptest.NewRequest(http.MethodPost, "/user_login", strings.NewReader("username=admin&password=wrong"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-Forwarded-For", "10.0.0."+string(rune('1'+i)))
		req.RemoteAddr = "192.0.2.10:12345"
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d status = %d, want 401", i, rec.Code)
		}
	}

	// Next attempt from the same RemoteAddr with a different XFF must be rate-limited.
	req := httptest.NewRequest(http.MethodPost, "/user_login", strings.NewReader("username=admin&password=wrong"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Forwarded-For", "203.0.113.99")
	req.RemoteAddr = "192.0.2.10:12345"
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("rate-limited attempt status = %d, want 429", rec.Code)
	}
}

func TestBearerAPITokenAndWhoAmI(t *testing.T) {
	gin.SetMode(gin.TestMode)
	users := &model.UserConfig{
		Users: []*model.User{
			{UserName: "admin", UserPass: "admin", IsAdmin: true},
			{UserName: "alice", UserPass: "alice-pass", IsAdmin: false},
		},
		APITokens: []*model.APIToken{
			{Name: "admin-rw", Token: "secret-rw-token", UserName: "admin", ReadOnly: false},
			{Name: "alice-ro", Token: "secret-ro-token", UserName: "alice", ReadOnly: true},
		},
	}
	s, err := server.New("test-server", 1111, users, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Shutdown(context.Background()) })

	c1, p1 := net.Pipe()
	defer p1.Close()
	s.RegisterAgent("admin", "z1", "agent-1", c1)

	jwt, err := auth.NewJwtValidator([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	h := New(s, auth.NewUserValidator(users), jwt)
	restHandler, err := NewRESTHandler(h)
	if err != nil {
		t.Fatal(err)
	}

	r := gin.New()
	r.Use(h.SessionFilter)
	h.addAPIRouter(r, restHandler)

	// Invalid bearer token -> 401.
	badReq := httptest.NewRequest(http.MethodGet, "/api/v1/whoami", nil)
	badReq.Header.Set("Authorization", "Bearer invalid")
	badRec := httptest.NewRecorder()
	r.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusUnauthorized {
		t.Fatalf("invalid token status = %d, want 401", badRec.Code)
	}

	// Read-only token GET /api/v1/whoami -> 200 with expected metadata.
	roGet := httptest.NewRequest(http.MethodGet, "/api/v1/whoami", nil)
	roGet.Header.Set("Authorization", "Bearer secret-ro-token")
	roGetRec := httptest.NewRecorder()
	r.ServeHTTP(roGetRec, roGet)
	if roGetRec.Code != http.StatusOK {
		t.Fatalf("ro whoami status = %d, want 200", roGetRec.Code)
	}
	var who map[string]interface{}
	if err := json.Unmarshal(roGetRec.Body.Bytes(), &who); err != nil {
		t.Fatal(err)
	}
	if who["user_name"] != "alice" || who["read_only"] != true || who["auth_type"] != "token" {
		t.Fatalf("unexpected whoami payload: %+v", who)
	}

	// Read-only token POST -> 403.
	roPost := httptest.NewRequest(http.MethodPost, "/api/v1/proxy/add",
		strings.NewReader("user_name=alice&zone_name=z1&remote_port=9091&local_addr=127.0.0.1:80&white_list_enable=false"))
	roPost.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	roPost.Header.Set("Authorization", "Bearer secret-ro-token")
	roPostRec := httptest.NewRecorder()
	r.ServeHTTP(roPostRec, roPost)
	if roPostRec.Code != http.StatusForbidden {
		t.Fatalf("ro POST status = %d, want 403", roPostRec.Code)
	}

	// Read-write token POST /api/v1/proxy/add -> 200 and returns non-zero ID.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	rwPost := httptest.NewRequest(http.MethodPost, "/api/v1/proxy/add",
		strings.NewReader("user_name=admin&zone_name=z1&remote_port="+
			strings.TrimSpace(strconvItoa(port))+"&local_addr=127.0.0.1:80&white_list_enable=false"))
	rwPost.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rwPost.Header.Set("Authorization", "Bearer secret-rw-token")
	rwPostRec := httptest.NewRecorder()
	r.ServeHTTP(rwPostRec, rwPost)
	if rwPostRec.Code != http.StatusOK {
		t.Fatalf("rw POST status = %d, body=%s", rwPostRec.Code, rwPostRec.Body.String())
	}
	var created map[string]interface{}
	if err := json.Unmarshal(rwPostRec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if id, _ := created["id"].(float64); id <= 0 {
		t.Fatalf("expected non-zero proxy id in response, got %+v", created)
	}
}

func strconvItoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

func TestEd25519SignedRequestsAndReplayProtection(t *testing.T) {
	gin.SetMode(gin.TestMode)
	pubRW, privRW, err := authsig.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	pubRO, privRO, err := authsig.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}

	users := &model.UserConfig{
		Users: []*model.User{
			{UserName: "admin", UserPass: "admin", IsAdmin: true},
			{UserName: "alice", UserPass: "alice-pass", IsAdmin: false},
		},
		APIKeys: []*model.APIKey{
			{ID: "k-rw", PublicKey: authsig.FormatPublicKey(pubRW), UserName: "admin", ReadOnly: false},
			{ID: "k-ro", PublicKey: authsig.FormatPublicKey(pubRO), UserName: "alice", ReadOnly: true},
		},
	}
	s, err := server.New("test-server", 1111, users, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Shutdown(context.Background()) })

	c1, p1 := net.Pipe()
	defer p1.Close()
	s.RegisterAgent("admin", "z1", "agent-1", c1)

	jwt, err := auth.NewJwtValidator([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	h := New(s, auth.NewUserValidator(users), jwt)
	restHandler, err := NewRESTHandler(h)
	if err != nil {
		t.Fatal(err)
	}

	r := gin.New()
	r.Use(h.SessionFilter)
	h.addAPIRouter(r, restHandler)

	// 1. Valid signed GET /api/v1/whoami succeeds and reports auth_type=ed25519.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/whoami", nil)
	if err := authsig.SignRequest(req, nil, "k-ro", privRO); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("signed whoami status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var who map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &who); err != nil {
		t.Fatal(err)
	}
	if who["user_name"] != "alice" || who["auth_type"] != "ed25519" || who["read_only"] != true {
		t.Fatalf("unexpected whoami: %+v", who)
	}

	// 2. Replaying the exact same signed request is rejected (401).
	replayRec := httptest.NewRecorder()
	r.ServeHTTP(replayRec, req)
	if replayRec.Code != http.StatusUnauthorized {
		t.Fatalf("replayed request status = %d, want 401", replayRec.Code)
	}

	// 3. Read-only Ed25519 key POST is rejected (403).
	roBody := "user_name=alice&zone_name=z1&remote_port=9092&local_addr=127.0.0.1:80&white_list_enable=false"
	roPost := httptest.NewRequest(http.MethodPost, "/api/v1/proxy/add", strings.NewReader(roBody))
	roPost.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if err := authsig.SignRequest(roPost, []byte(roBody), "k-ro", privRO); err != nil {
		t.Fatal(err)
	}
	roPostRec := httptest.NewRecorder()
	r.ServeHTTP(roPostRec, roPost)
	if roPostRec.Code != http.StatusForbidden {
		t.Fatalf("ro signed POST status = %d, want 403", roPostRec.Code)
	}

	// 4. Tampered body after signing is rejected (401).
	tampered := httptest.NewRequest(http.MethodPost, "/api/v1/proxy/add", strings.NewReader(roBody+"&tampered=1"))
	tampered.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if err := authsig.SignRequest(tampered, []byte(roBody), "k-rw", privRW); err != nil {
		t.Fatal(err)
	}
	tamperedRec := httptest.NewRecorder()
	r.ServeHTTP(tamperedRec, tampered)
	if tamperedRec.Code != http.StatusUnauthorized {
		t.Fatalf("tampered POST status = %d, want 401", tamperedRec.Code)
	}

	// 5. Valid read-write signed POST /api/v1/proxy/add succeeds (200) and body is readable by handler.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	rwBody := "user_name=admin&zone_name=z1&remote_port=" + strconvItoa(port) + "&local_addr=127.0.0.1:80&white_list_enable=false"
	rwPost := httptest.NewRequest(http.MethodPost, "/api/v1/proxy/add", strings.NewReader(rwBody))
	rwPost.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if err := authsig.SignRequest(rwPost, []byte(rwBody), "k-rw", privRW); err != nil {
		t.Fatal(err)
	}
	rwPostRec := httptest.NewRecorder()
	r.ServeHTTP(rwPostRec, rwPost)
	if rwPostRec.Code != http.StatusOK {
		t.Fatalf("rw signed POST status = %d, body=%s", rwPostRec.Code, rwPostRec.Body.String())
	}
}

func TestAuthExemptPaths(t *testing.T) {
	if !isAuthExempt("/healthz") || !isAuthExempt("/readyz") {
		t.Fatal("health probes must be auth exempt")
	}
	if isAuthExempt("/metrics") || isAuthExempt("/report") {
		t.Fatal("/metrics and /report must require authentication")
	}
}

func TestErrorStatusCodeSentinel(t *testing.T) {
	cases := []struct {
		err  error
		want int
	}{
		{model.ErrForbidden, http.StatusForbidden},
		{model.ErrConflict, http.StatusConflict},
		{model.ErrNotFound, http.StatusNotFound},
		{model.ErrInvalidArgument, http.StatusBadRequest},
	}
	for _, tc := range cases {
		if got := errorStatusCode(tc.err); got != tc.want {
			t.Fatalf("errorStatusCode(%v) = %d, want %d", tc.err, got, tc.want)
		}
	}
}
