package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/pprof"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/cntechpower/anywhere/constants"
	"github.com/cntechpower/anywhere/dao"
	"github.com/cntechpower/anywhere/internal/log"
	"github.com/cntechpower/anywhere/internal/metrics"
	"github.com/cntechpower/anywhere/model"
	"github.com/cntechpower/anywhere/pkg/p2p"
	"github.com/cntechpower/anywhere/server/api"
	"github.com/cntechpower/anywhere/server/cmd"
	"github.com/cntechpower/anywhere/server/conf"
	"github.com/cntechpower/anywhere/server/server"
	tlsutil "github.com/cntechpower/anywhere/tls"
)

const (
	// shutdownTimeout bounds the graceful shutdown of listeners and tunnels.
	shutdownTimeout = 10 * time.Second
)

// server global config
var version string

var (
	logLevel   string
	logFormat  string
	configFile string
	dataDir    string
	staticDir  string
	pprofAddr     string
	p2pPort       int
	p2pPublicAddr string
	httpProxyAddr string
)

func main() {
	defaultLevel := os.Getenv("ANYWHERE_LOG_LEVEL")
	if defaultLevel == "" {
		defaultLevel = "info"
	}
	defaultFormat := os.Getenv("ANYWHERE_LOG_FORMAT")
	if defaultFormat == "" {
		defaultFormat = "text"
	}

	var rootCmd = &cobra.Command{
		Use:   "anywhered",
		Short: "This is A Proxy Server ",
		Long:  "anywhere server - " + version,
		PersistentPreRunE: func(_ *cobra.Command, _ []string) error {
			conf.SetConfigFile(configFile)
			return log.Init(logLevel, logFormat)
		},
	}
	rootCmd.PersistentFlags().StringVar(&logLevel, "log-level", defaultLevel, "log level (debug|info|warn|error)")
	rootCmd.PersistentFlags().StringVar(&logFormat, "log-format", defaultFormat, "log format (text|json)")
	rootCmd.PersistentFlags().StringVar(&configFile, "config", constants.SystemConfigFile, "path to anywhered configuration file")

	var startCmd = &cobra.Command{
		Use:   "start",
		Short: "start anywhered service",
		Long:  "anywhere server Version 0.0.1 -" + version,
		Run: func(cmd *cobra.Command, args []string) {
			if err := run(cmd, args); err != nil {
				log.Fatalf(log.NewHeader("serverMain"), "%s", err.Error())
			}
		},
	}
	startCmd.Flags().StringVar(&dataDir, "data-dir", "", "directory for SQLite state (defaults to current working directory)")
	startCmd.Flags().StringVar(&staticDir, "static-dir", "./static", "directory containing built web UI assets")
	startCmd.Flags().StringVar(&pprofAddr, "pprof-addr", "", "optional listen address for net/http/pprof (e.g. 127.0.0.1:6060)")
	startCmd.Flags().IntVar(&p2pPort, "p2p-port", 0, "optional UDP port for built-in P2P hole-punching rendezvous coordinator (0 disables)")
	startCmd.Flags().StringVar(&p2pPublicAddr, "p2p-public-addr", "", "advertised UDP host:port for P2P rendezvous (e.g. 203.0.113.10:1112)")
	startCmd.Flags().StringVar(&httpProxyAddr, "http-proxy-addr", "", "optional listen address for L7 HTTP Host-header reverse proxy (routes remark 'host:<domain>')")

	rootCmd.AddCommand(startCmd)
	rootCmd.AddCommand(cmd.Agent())
	rootCmd.AddCommand(cmd.Config())
	rootCmd.AddCommand(cmd.Conn())

	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}

func startPprofServer(addr string) *http.Server {
	if addr == "" {
		return nil
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		log.Infof(log.NewHeader("pprof"), "listening on %s", addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Errorf(log.NewHeader("pprof"), "pprof server error: %v", err)
		}
	}()
	return srv
}

func run(_ *cobra.Command, _ []string) error {
	h := log.NewHeader("serverMain")
	if dataDir != "" && os.Getenv("ANYWHERE_DB_DSN") == "" {
		if err := os.MkdirAll(dataDir, 0o750); err != nil {
			return err
		}
		dbPath := filepath.Join(dataDir, "proxy.db?_busy_timeout=5000&_journal_mode=WAL&_synchronous=NORMAL")
		_ = os.Setenv("ANYWHERE_DB_DSN", dbPath)
	}

	if err := dao.InitE(model.GetPersistModels()); err != nil {
		return err
	}
	defer dao.Close()

	if err := conf.Init(); err != nil {
		return err
	}
	cfg := conf.Current()
	s, err := server.New(
		cfg.ServerId,
		cfg.MainPort,
		cfg.User,
		time.Duration(cfg.ProxyConnIdleTimeoutSeconds)*time.Second,
	)
	if err != nil {
		return err
	}

	sigCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithCancel(sigCtx)
	defer cancel()

	tlsConfig, reloadTLS, err := tlsutil.ParseReloadableServerTlsConfig(
		cfg.AgentSsl.CertFile,
		cfg.AgentSsl.KeyFile,
		cfg.AgentSsl.CaFile,
	)
	if err != nil {
		return err
	}
	s.SetCredentials(tlsConfig)
	if exp, expErr := tlsutil.CertExpiryUnix(cfg.AgentSsl.CertFile); expErr == nil {
		metrics.TLSCertExpirySeconds.WithLabelValues("agent_server").Set(exp)
	}
	if cfg.HttpSSL != nil && cfg.HttpSSL.CertFile != "" {
		if exp, expErr := tlsutil.CertExpiryUnix(cfg.HttpSSL.CertFile); expErr == nil {
			metrics.TLSCertExpirySeconds.WithLabelValues("http_server").Set(exp)
		}
	}

	if err := s.Start(ctx); err != nil {
		return err
	}

	apiExitChan := make(chan error, 2)
	if err := api.StartWithStaticDir(ctx, s, tlsConfig, staticDir, apiExitChan); err != nil {
		return err
	}

	pprofSrv := startPprofServer(pprofAddr)
	if _, err := s.StartHTTPReverseProxy(ctx, httpProxyAddr); err != nil {
		return err
	}

	var rvSrv *p2p.RendezvousServer
	if p2pPort > 0 {
		var rvErr error
		rvSrv, rvErr = p2p.ListenRendezvous(fmt.Sprintf(":%d", p2pPort))
		if rvErr != nil {
			return rvErr
		}
		advertised := p2pPublicAddr
		if advertised == "" {
			advertised = fmt.Sprintf("127.0.0.1:%d", p2pPort)
		}
		s.SetP2PRendezvousAddr(advertised)
		go func() {
			h.Info("p2p rendezvous server listening", "port", p2pPort, "advertised", advertised)
			if err := rvSrv.Serve(ctx); err != nil {
				h.Error("p2p rendezvous server error", "error", err)
			}
		}()
		defer func() { _ = rvSrv.Close() }()
	}

	sighupCh := make(chan os.Signal, 1)
	signal.Notify(sighupCh, syscall.SIGHUP)
	defer signal.Stop(sighupCh)

loop:
	for {
		select {
		case <-sighupCh:
			newCfg, loadErr := conf.Load()
			if loadErr != nil {
				metrics.ConfigReloadsTotal.WithLabelValues("config", "error").Inc()
				h.Error("SIGHUP config reload failed", "config_file", conf.ConfigFile(), "error", loadErr)
			} else {
				conf.SetCurrent(newCfg)
				s.GetUserValidator().Reload(newCfg.User)
				metrics.ConfigReloadsTotal.WithLabelValues("config", "ok").Inc()
				h.Info("reloaded user/token/key configuration", "config_file", conf.ConfigFile())
			}
			if tlsErr := reloadTLS(); tlsErr != nil {
				metrics.ConfigReloadsTotal.WithLabelValues("tls", "error").Inc()
				h.Error("SIGHUP TLS certificate reload failed", "error", tlsErr)
			} else {
				metrics.ConfigReloadsTotal.WithLabelValues("tls", "ok").Inc()
				if cur := conf.Current(); cur != nil && cur.AgentSsl != nil {
					if exp, expErr := tlsutil.CertExpiryUnix(cur.AgentSsl.CertFile); expErr == nil {
						metrics.TLSCertExpirySeconds.WithLabelValues("agent_server").Set(exp)
					}
				}
				h.Info("reloaded server TLS certificate")
			}
		case <-sigCtx.Done():
			h.Infof("shutdown signal received")
			break loop
		case err := <-apiExitChan:
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				h.Errorf("api server exited unexpectedly: %v", err)
			}
			break loop
		}
	}

	cancel()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer shutdownCancel()
	if pprofSrv != nil {
		_ = pprofSrv.Shutdown(shutdownCtx)
	}
	if err := s.Shutdown(shutdownCtx); err != nil {
		h.Errorf("graceful shutdown error: %v", err)
		return err
	}
	h.Infof("server stopped")
	return nil
}
