package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/cntechpower/anywhere/pkg/client"
)

func TestCLICommandsAndDiagnose(t *testing.T) {
	var deletedID string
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
