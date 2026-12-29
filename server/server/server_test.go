package server

import (
	"context"
	"fmt"
	"net"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/cntechpower/anywhere/dao"
	configDao "github.com/cntechpower/anywhere/dao/config"
	"github.com/cntechpower/anywhere/model"
)

func TestMain(m *testing.M) {
	_ = os.Setenv("ANYWHERE_DB_DSN", "file::memory:?cache=shared")
	dao.Init(model.GetPersistModels())
	code := m.Run()
	dao.Close()
	os.Exit(code)
}

func shutdownServer(t *testing.T, s *Server) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
}

func newTestServer(t *testing.T) *Server {
	t.Helper()
	s, err := New("test-server", 1111, &model.UserConfig{Users: []*model.User{
		{UserName: "admin", UserPass: "admin"},
	}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestConcurrentZoneAccess is the regression test for the "concurrent map read
// and map write" panic: RegisterAgent mutated the zones map without a lock
// while list/summary calls iterated it.
func TestConcurrentZoneAccess(t *testing.T) {
	s := newTestServer(t)
	defer shutdownServer(t, s)

	peers := make([]net.Conn, 0, 32)
	defer func() {
		for _, p := range peers {
			_ = p.Close()
		}
	}()

	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		serverConn, peer := net.Pipe()
		peers = append(peers, peer)
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			s.RegisterAgent("admin", fmt.Sprintf("zone-%d", i%4), fmt.Sprintf("agent-%d", i), serverConn)
		}(i)
	}
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				s.ListZones()
				s.ListAgentInfo()
				s.ListProxyConfigs()
				s.GetSummary()
			}
		}()
	}
	wg.Wait()

	if got := len(s.ListZones()); got != 4 {
		t.Fatalf("zone count = %d, want 4", got)
	}
	if got := len(s.ListAgentInfo()); got != 32 {
		t.Fatalf("agent count = %d, want 32", got)
	}
}

func TestGetSummaryReturnsCopy(t *testing.T) {
	s := newTestServer(t)
	defer shutdownServer(t, s)

	s.statusRwMutex.Lock()
	s.statusCache.ProxyNetworkFlowTop10 = []*model.ProxyConfig{{LocalAddr: "a"}}
	s.statusRwMutex.Unlock()

	got := s.GetSummary()
	got.ProxyNetworkFlowTop10[0] = &model.ProxyConfig{LocalAddr: "mutated"}

	again := s.GetSummary()
	if again.ProxyNetworkFlowTop10[0].LocalAddr != "a" {
		t.Fatal("GetSummary must return a copy of the top lists")
	}
}

func TestShutdownIsIdempotent(t *testing.T) {
	s := newTestServer(t)
	shutdownServer(t, s)
	shutdownServer(t, s)
}

func TestRestorePersistedZonesAndRemoveOfflineProxy(t *testing.T) {
	s := newTestServer(t)
	defer shutdownServer(t, s)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	cfg, err := model.NewProxyConfig("admin", "offline-zone", port, "127.0.0.1:8080", false, "", model.ListenTypeTCP)
	if err != nil {
		t.Fatal(err)
	}
	if err := configDao.Save(cfg); err != nil {
		t.Fatal(err)
	}
	if err := s.restorePersistedZones(); err != nil {
		t.Fatal(err)
	}
	list := s.ListProxyConfigs()
	found := false
	for _, item := range list {
		if item.ZoneName == "offline-zone" && item.RemotePort == port {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("expected persisted offline zone proxy config to be listed")
	}
	if err := s.RemoveProxyConfigById(cfg.ID); err != nil {
		t.Fatalf("RemoveProxyConfigById: %v", err)
	}
	for _, item := range s.ListProxyConfigs() {
		if item.ZoneName == "offline-zone" && item.RemotePort == port {
			t.Fatal("expected offline zone proxy config to be removed")
		}
	}
}

func TestProxyRemarkAndToggle(t *testing.T) {
	s := newTestServer(t)
	defer shutdownServer(t, s)

	c1, c2 := net.Pipe()
	defer func() { _ = c1.Close(); _ = c2.Close() }()
	s.RegisterAgent("admin", "toggle-zone", "agent-t", c1)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	cfg, err := s.AddProxyConfigAndReturn("admin", "toggle-zone", port, "127.0.0.1:80", false, "", model.ListenTypeTCP)
	if err != nil {
		t.Fatalf("AddProxyConfigAndReturn: %v", err)
	}
	if !cfg.IsEnabled() {
		t.Fatal("new proxy config must default to enabled")
	}

	updated, err := s.UpdateProxyConfigRemarkById(cfg.ID, "my-service")
	if err != nil || updated.Remark != "my-service" {
		t.Fatalf("UpdateProxyConfigRemarkById = (%+v, %v)", updated, err)
	}

	disabled, err := s.SetProxyConfigEnabledById(cfg.ID, false)
	if err != nil || disabled.IsEnabled() {
		t.Fatalf("disable failed: (%+v, %v)", disabled, err)
	}

	enabled, err := s.SetProxyConfigEnabledById(cfg.ID, true)
	if err != nil || !enabled.IsEnabled() {
		t.Fatalf("re-enable failed: (%+v, %v)", enabled, err)
	}
}

func TestIsHandshakeNoiseErr(t *testing.T) {
	cases := []string{
		"tls: first record does not look like a TLS handshake",
		"tls: client didn't provide a certificate",
		"tls: client offered only unsupported versions: [302 301]",
		"tls: no cipher suite supported by both client and server",
	}
	for _, msg := range cases {
		if !isHandshakeNoiseErr(errString(msg)) {
			t.Fatalf("expected %q to be classified as noise", msg)
		}
	}
	if isHandshakeNoiseErr(errString("unexpected internal panic state")) {
		t.Fatal("unexpected error must not be classified as noise")
	}
}

type errString string

func (e errString) Error() string { return string(e) }
