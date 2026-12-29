package server

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"strings"
	"time"

	"github.com/cntechpower/anywhere/internal/log"
	"github.com/cntechpower/anywhere/model"
)

// StartHTTPReverseProxy starts an optional L7 HTTP Host-header reverse proxy
// listener on listenAddr (e.g. ":8080"). It routes requests whose Host matches
// a rule's Remark convention "host:<hostname>" (case-insensitive) over that
// rule's zone tunnel using yamux TCP streams.
func (s *Server) StartHTTPReverseProxy(ctx context.Context, listenAddr string) (*http.Server, error) {
	listenAddr = strings.TrimSpace(listenAddr)
	if listenAddr == "" {
		return nil, nil
	}
	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return nil, fmt.Errorf("listen http proxy %s: %w", listenAddr, err)
	}
	srv := &http.Server{
		Addr:              listenAddr,
		Handler:           s.httpReverseProxyHandler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.NewHeader("httpProxy").Info("L7 HTTP Host-header proxy listening", "addr", listenAddr)
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.NewHeader("httpProxy").Warn("http proxy exited", "error", err)
		}
	}()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	return srv, nil
}

func (s *Server) matchProxyByHost(host string) *model.ProxyConfig {
	h := hostOnly(host)
	if h == "" {
		return nil
	}
	for _, cfg := range s.ListProxyConfigs() {
		if cfg == nil || !cfg.IsEnabled() || cfg.ListenType == model.ListenTypeUDP {
			continue
		}
		remark := strings.TrimSpace(cfg.Remark)
		if !strings.HasPrefix(strings.ToLower(remark), "host:") {
			continue
		}
		candidate := strings.ToLower(strings.TrimSpace(remark[len("host:"):]))
		if candidate == h {
			return cfg
		}
	}
	return nil
}

func hostOnly(raw string) string {
	raw = strings.TrimSpace(strings.ToLower(raw))
	if h, _, err := net.SplitHostPort(raw); err == nil {
		return h
	}
	return raw
}

func (s *Server) httpReverseProxyHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cfg := s.matchProxyByHost(r.Host)
		if cfg == nil {
			http.Error(w, "no matching tunnel route for host "+r.Host, http.StatusBadGateway)
			return
		}
		z, ok := s.getZone(cfg.UserName, cfg.ZoneName)
		if !ok {
			http.Error(w, "zone offline: "+cfg.ZoneName, http.StatusBadGateway)
			return
		}
		transport := &http.Transport{
			DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
				return z.OpenTCPConn(cfg.RemotePort, cfg.LocalAddr)
			},
			DisableKeepAlives: true,
		}
		proxy := &httputil.ReverseProxy{
			Director: func(req *http.Request) {
				req.URL.Scheme = "http"
				req.URL.Host = cfg.LocalAddr
			},
			Transport: transport,
			ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, err error) {
				http.Error(rw, "tunnel upstream error: "+err.Error(), http.StatusBadGateway)
			},
		}
		proxy.ServeHTTP(w, r)
	})
}
