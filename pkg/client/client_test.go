package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientBearerAuthAndEndpoints(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":401,"data":"invalid api token"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/whoami":
			_ = json.NewEncoder(w).Encode(WhoAmI{UserName: "admin", IsAdmin: true, AuthType: "token"})
		case "/api/v1/proxy/list":
			_ = json.NewEncoder(w).Encode([]ProxyConfig{{ID: 7, UserName: "admin", ZoneName: "z1", RemotePort: 8080, LocalAddr: "127.0.0.1:80"}})
		case "/api/v1/support/ip":
			_ = json.NewEncoder(w).Encode("203.0.113.5")
		case "/api/v1/proxy/toggle":
			if err := r.ParseForm(); err != nil || r.FormValue("id") != "7" || r.FormValue("enabled") != "false" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			disabled := false
			_ = json.NewEncoder(w).Encode(ProxyConfig{ID: 7, UserName: "admin", ZoneName: "z1", RemotePort: 8080, LocalAddr: "127.0.0.1:80", Enabled: &disabled})
		case "/api/v1/proxy/remark":
			if err := r.ParseForm(); err != nil || r.FormValue("id") != "7" || r.FormValue("remark") != "home vnc" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(ProxyConfig{ID: 7, UserName: "admin", ZoneName: "z1", RemotePort: 8080, LocalAddr: "127.0.0.1:80", Remark: "home vnc"})
		case "/api/v1/proxy/p2p":
			if err := r.ParseForm(); err != nil || r.FormValue("id") != "7" || r.FormValue("prefer_p2p") != "true" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			prefer := true
			_ = json.NewEncoder(w).Encode(ProxyConfig{ID: 7, UserName: "admin", ZoneName: "z1", RemotePort: 8080, LocalAddr: "127.0.0.1:80", PreferP2P: &prefer})
		case "/api/v1/proxy/delete":
			if err := r.ParseForm(); err != nil || r.FormValue("id") != "7" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"code": 200, "message": "OK"})
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode("not found")
		}
	}))
	defer srv.Close()

	c, err := New(Options{BaseURL: srv.URL, Token: "test-token"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	who, err := c.WhoAmI(ctx)
	if err != nil || who.UserName != "admin" || !who.IsAdmin {
		t.Fatalf("WhoAmI = (%+v, %v)", who, err)
	}
	proxies, err := c.ListProxies(ctx)
	if err != nil || len(proxies) != 1 || proxies[0].ID != 7 {
		t.Fatalf("ListProxies = (%+v, %v)", proxies, err)
	}
	ip, err := c.SupportIP(ctx)
	if err != nil || ip != "203.0.113.5" {
		t.Fatalf("SupportIP = (%q, %v)", ip, err)
	}
	toggled, err := c.ToggleProxy(ctx, 7, false)
	if err != nil || toggled.IsEnabled() {
		t.Fatalf("ToggleProxy = (%+v, %v)", toggled, err)
	}
	remarked, err := c.UpdateProxyRemark(ctx, 7, "home vnc")
	if err != nil || remarked.Remark != "home vnc" {
		t.Fatalf("UpdateProxyRemark = (%+v, %v)", remarked, err)
	}
	p2pCfg, err := c.SetProxyPreferP2P(ctx, 7, true)
	if err != nil || !p2pCfg.IsPreferP2P() {
		t.Fatalf("SetProxyPreferP2P = (%+v, %v)", p2pCfg, err)
	}
	if err := c.DeleteProxy(ctx, 7); err != nil {
		t.Fatalf("DeleteProxy: %v", err)
	}

	// Verify APIError decoding on unauthorized client.
	badClient, err := New(Options{BaseURL: srv.URL, Token: "wrong"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = badClient.WhoAmI(ctx)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 APIError, got %v", err)
	}
}
