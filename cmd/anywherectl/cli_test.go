package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/cntechpower/anywhere/pkg/authsig"
	"github.com/cntechpower/anywhere/pkg/client"
)

func TestCLICommandsAndDiagnose(t *testing.T) {
	var deletedID, toggledID, toggledVal, remarkedID, remarkedVal, p2pID, p2pVal string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-123" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":401,"data":"invalid api token"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/whoami":
			_ = json.NewEncoder(w).Encode(client.WhoAmI{UserName: "admin", IsAdmin: true, AuthType: "token"})
		case "/api/v1/proxy/list":
			_ = json.NewEncoder(w).Encode([]client.ProxyConfig{
				{ID: 11, UserName: "admin", ZoneName: "z1", RemotePort: 8080, LocalAddr: "127.0.0.1:80", ListenType: "tcp"},
				{ID: 12, UserName: "admin", ZoneName: "z2", RemotePort: 9090, LocalAddr: "127.0.0.1:90", ListenType: "tcp", IsWhitelistOn: true, WhitelistIps: ""},
			})
		case "/api/v1/agent/list":
			_ = json.NewEncoder(w).Encode([]client.Agent{
				{UserName: "admin", ZoneName: "z1", AgentID: "a1", LastAckRcv: time.Now().UTC().Format(time.RFC3339)},
			})
		case "/api/v1/whitelist/denys":
			_ = json.NewEncoder(w).Encode([]client.WhitelistDeny{
				{ID: 1, UserName: "admin", ZoneName: "z2", LocalAddr: "127.0.0.1:90", IP: "1.2.3.4", Ctime: time.Now().Unix()},
			})
		case "/api/v1/support/ip":
			_ = json.NewEncoder(w).Encode("198.51.100.7")
		case "/api/v1/proxy/toggle":
			_ = r.ParseForm()
			toggledID = r.FormValue("id")
			toggledVal = r.FormValue("enabled")
			enabled := toggledVal == "true"
			_ = json.NewEncoder(w).Encode(client.ProxyConfig{ID: 11, Enabled: &enabled})
		case "/api/v1/proxy/remark":
			_ = r.ParseForm()
			remarkedID = r.FormValue("id")
			remarkedVal = r.FormValue("remark")
			_ = json.NewEncoder(w).Encode(client.ProxyConfig{ID: 11, Remark: remarkedVal})
		case "/api/v1/proxy/p2p":
			_ = r.ParseForm()
			p2pID = r.FormValue("id")
			p2pVal = r.FormValue("prefer_p2p")
			prefer := p2pVal == "true"
			_ = json.NewEncoder(w).Encode(client.ProxyConfig{ID: 11, PreferP2P: &prefer})
		case "/api/v1/proxy/delete":
			_ = r.ParseForm()
			deletedID = r.FormValue("id")
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"code": 200, "message": "OK"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cfgPath := filepath.Join(t.TempDir(), "config.json")

	// 1. auth login --api-token saves credentials.
	var out, errOut bytes.Buffer
	root, _ := newRootCmd(&out, &errOut, cfgPath)
	root.SetArgs([]string{"auth", "login", "--server", srv.URL, "--api-token", "tok-123", "-o", "json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("auth login failed: %v", err)
	}

	// 2. diagnose healthy port 8080.
	out.Reset()
	root, _ = newRootCmd(&out, &errOut, cfgPath)
	root.SetArgs([]string{"diagnose", "--port", "8080"})
	if err := root.Execute(); err != nil {
		t.Fatalf("diagnose 8080 failed: %v", err)
	}
	var report diagnoseReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("unmarshal diagnose: %v (raw=%s)", err, out.String())
	}
	if !report.Healthy || len(report.Issues) != 0 {
		t.Fatalf("expected healthy report for 8080, got %+v", report)
	}

	// 3. diagnose unhealthy port 9090 (empty whitelist + no agent in z2 + deny record).
	out.Reset()
	root, _ = newRootCmd(&out, &errOut, cfgPath)
	root.SetArgs([]string{"diagnose", "--port", "9090"})
	if err := root.Execute(); err != nil {
		t.Fatalf("diagnose 9090 failed: %v", err)
	}
	report = diagnoseReport{}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Healthy || len(report.Issues) < 2 {
		t.Fatalf("expected unhealthy report with multiple issues for 9090, got %+v", report)
	}

	// 4. proxy add --allow-my-ip --dry-run produces JSON preview with /32 CIDR.
	out.Reset()
	root, _ = newRootCmd(&out, &errOut, cfgPath)
	root.SetArgs([]string{"proxy", "add", "--zone", "z1", "--port", "8888", "--target", "127.0.0.1:88", "--allow-my-ip", "--dry-run"})
	if err := root.Execute(); err != nil {
		t.Fatalf("proxy add dry-run failed: %v", err)
	}
	if !bytes.Contains(out.Bytes(), []byte("198.51.100.7/32")) {
		t.Fatalf("expected caller IP CIDR in dry-run output, got: %s", out.String())
	}

	// 4b. proxy toggle & remark resolve ID 11 by --port.
	out.Reset()
	root, _ = newRootCmd(&out, &errOut, cfgPath)
	root.SetArgs([]string{"proxy", "toggle", "--port", "8080", "--enabled=false"})
	if err := root.Execute(); err != nil {
		t.Fatalf("proxy toggle --port failed: %v", err)
	}
	if toggledID != "11" || toggledVal != "false" {
		t.Fatalf("toggle got id=%q enabled=%q, want 11/false", toggledID, toggledVal)
	}
	out.Reset()
	root, _ = newRootCmd(&out, &errOut, cfgPath)
	root.SetArgs([]string{"proxy", "remark", "--port", "8080", "--remark", "dev api"})
	if err := root.Execute(); err != nil {
		t.Fatalf("proxy remark --port failed: %v", err)
	}
	if remarkedID != "11" || remarkedVal != "dev api" {
		t.Fatalf("remark got id=%q remark=%q, want 11/dev api", remarkedID, remarkedVal)
	}

	// 4c. proxy p2p resolves ID 11 by --port.
	out.Reset()
	root, _ = newRootCmd(&out, &errOut, cfgPath)
	root.SetArgs([]string{"proxy", "p2p", "--port", "8080", "--enabled=true"})
	if err := root.Execute(); err != nil {
		t.Fatalf("proxy p2p --port failed: %v", err)
	}
	if p2pID != "11" || p2pVal != "true" {
		t.Fatalf("p2p got id=%q prefer_p2p=%q, want 11/true", p2pID, p2pVal)
	}

	// 5. proxy delete --port 8080 resolves ID 11 and deletes it.
	out.Reset()
	root, _ = newRootCmd(&out, &errOut, cfgPath)
	root.SetArgs([]string{"proxy", "delete", "--port", "8080"})
	if err := root.Execute(); err != nil {
		t.Fatalf("proxy delete --port failed: %v", err)
	}
	if deletedID != "11" {
		t.Fatalf("deletedID = %q, want 11", deletedID)
	}

	// 6. Unauthorized token yields exitAuth (3).
	out.Reset()
	root, _ = newRootCmd(&out, &errOut, cfgPath)
	root.SetArgs([]string{"--token", "bad-token", "auth", "whoami"})
	err := root.Execute()
	if code := exitCodeFor(err); code != exitAuth {
		t.Fatalf("exitCodeFor(401) = %d, want %d (err=%v)", code, exitAuth, err)
	}
}

func TestCLIKeygenAndEd25519AuthFlow(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	keyPath := filepath.Join(dir, "agent.key")

	// 1. Run `auth keygen` to generate keypair.
	var out, errOut bytes.Buffer
	root, _ := newRootCmd(&out, &errOut, cfgPath)
	root.SetArgs([]string{"auth", "keygen", "--id", "my-ai", "--out", keyPath, "--user", "admin", "-o", "json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("auth keygen failed: %v", err)
	}
	var kg map[string]interface{}
	if err := json.Unmarshal(out.Bytes(), &kg); err != nil {
		t.Fatalf("unmarshal keygen output: %v", err)
	}
	pubStr, _ := kg["public_key"].(string)
	pub, err := authsig.ParsePublicKey(pubStr)
	if err != nil {
		t.Fatalf("invalid generated public key %q: %v", pubStr, err)
	}

	// 2. Start a mock server that verifies Ed25519 signatures using pub.
	nonces := authsig.NewNonceCache(2 * authsig.MaxClockSkew)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if err := authsig.VerifyRequest(pub, r, body, nonces, time.Now()); err != nil {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":401,"data":"` + err.Error() + `"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(client.WhoAmI{UserName: "admin", IsAdmin: true, AuthType: "ed25519"})
	}))
	defer srv.Close()

	// 3. `auth login --key-id --private-key` verifies and saves config.
	out.Reset()
	root, _ = newRootCmd(&out, &errOut, cfgPath)
	root.SetArgs([]string{"auth", "login", "--server", srv.URL, "--key-id", "my-ai", "--private-key", keyPath, "-o", "json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("auth login with ed25519 failed: %v", err)
	}

	// 4. Subsequent `auth whoami` automatically signs using saved keypair.
	out.Reset()
	root, _ = newRootCmd(&out, &errOut, cfgPath)
	root.SetArgs([]string{"auth", "whoami", "-o", "json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("auth whoami with saved ed25519 key failed: %v", err)
	}
	var who client.WhoAmI
	if err := json.Unmarshal(out.Bytes(), &who); err != nil {
		t.Fatal(err)
	}
	if who.UserName != "admin" || who.AuthType != "ed25519" {
		t.Fatalf("unexpected whoami: %+v", who)
	}
}
