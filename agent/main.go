package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/pprof"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/cntechpower/anywhere/agent/agent"
	"github.com/cntechpower/anywhere/agent/handler"
	"github.com/cntechpower/anywhere/constants"
	"github.com/cntechpower/anywhere/internal/log"
)

var serverPort int
var serverIp, agentId, user, password, certFile, keyFile, caFile string
var zoneName, version string
var tlsServerName string
var tlsInsecure bool

var grpcAddress string
var connIdToKill int
var muxConns int
var logLevel string
var logFormat string
var pprofAddr string
var healthAddr string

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
		Use:   "anywhere --help",
		Short: "This is A Proxy Agent ",
		Long:  "anywhere agent - " + version,
		PersistentPreRunE: func(_ *cobra.Command, _ []string) error {
			return log.Init(logLevel, logFormat)
		},
		Run: func(cmd *cobra.Command, args []string) {
			if err := run(cmd, args); err != nil {
				log.Fatalf(log.NewHeader("agentMain"), "%s", err.Error())
			}
		},
	}
	var connCmd = &cobra.Command{
		Use:   "conn",
		Short: "conn admin interface",
		Long:  `conn admin interface.`,
	}

	var connListCmd = &cobra.Command{
		Use:   "list",
		Short: "list conns",
		Long:  `list anywhere conns.`,
		Run: func(cmd *cobra.Command, args []string) {
			if err := handler.ListConnections(grpcAddress); err != nil {
				fmt.Printf("error query conn list: %+v\n", err)
			}
		},
	}

	var connKillCmd = &cobra.Command{
		Use:   "kill",
		Short: "kill conn",
		Long:  `kill anywhere conn.`,
		Run: func(cmd *cobra.Command, args []string) {
			if err := handler.KillConn(grpcAddress, connIdToKill); err != nil {
				fmt.Printf("error query agent list: %+v\n", err)
			}
		},
	}
	var connFlushCmd = &cobra.Command{
		Use:   "flush",
		Short: "flush conn",
		Long:  `flush anywhere conn.`,
		Run: func(cmd *cobra.Command, args []string) {
			if err := handler.FlushConns(grpcAddress); err != nil {
				fmt.Printf("error query agent list: %+v\n", err)
			}
		},
	}
	var statusCmd = &cobra.Command{
		Use:   "status",
		Short: "status",
		Long:  `show agent status`,
		Run: func(cmd *cobra.Command, args []string) {
			if err := handler.ShowStatus(grpcAddress); err != nil {
				fmt.Printf("error query agent status: %+v\n", err)
			}
		},
	}
	rootCmd.PersistentFlags().StringVar(&logLevel, "log-level", defaultLevel, "log level (debug|info|warn|error)")
	rootCmd.PersistentFlags().StringVar(&logFormat, "log-format", defaultFormat, "log format (text|json)")
	rootCmd.PersistentFlags().StringVar(&pprofAddr, "pprof-addr", "", "optional listen address for net/http/pprof (e.g. 127.0.0.1:6061)")
	rootCmd.PersistentFlags().StringVar(&healthAddr, "health-addr", "", "optional listen address for agent /healthz probe (e.g. 127.0.0.1:1115)")
	rootCmd.PersistentFlags().StringVarP(&serverIp, "server-ip", "s", "127.0.0.1", "anywhered server address")
	rootCmd.PersistentFlags().IntVarP(&serverPort, "server-port", "p", 1111, "anywhered server port")
	rootCmd.PersistentFlags().StringVarP(&zoneName, "zone-name", "z", "asia-shanghai", "anywhere agent group(s), comma-separated for multi-zone")
	rootCmd.PersistentFlags().StringVarP(&agentId, "agent-id", "i", "anywhere-agent-1", "anywhere agent id")
	rootCmd.PersistentFlags().StringVar(&grpcAddress, "grpc-address", "127.0.0.1:1110", "anywhere agent grpc address (loopback only)")
	rootCmd.PersistentFlags().StringVarP(&user, "user", "u", "none", "anywhere user")
	rootCmd.PersistentFlags().StringVarP(&password, "pass", "", "none", "anywhere password (or set ANYWHERE_AGENT_PASSWORD)")
	rootCmd.PersistentFlags().StringVar(&certFile, "cert", "credential/client.crt", "cert file")
	rootCmd.PersistentFlags().StringVar(&keyFile, "key", "credential/client.key", "key file")
	rootCmd.PersistentFlags().StringVar(&caFile, "ca", "credential/ca.crt", "ca file")
	rootCmd.PersistentFlags().StringVar(&tlsServerName, "tls-server-name", "anywhere.local",
		"server certificate name (must match a SAN of the server certificate)")
	rootCmd.PersistentFlags().BoolVar(&tlsInsecure, "tls-insecure", false,
		"skip server certificate verification (only for legacy certificates, insecure)")
	rootCmd.PersistentFlags().IntVar(&muxConns, "mux-conns", constants.DefaultMuxConns,
		"number of parallel multiplexed mTLS connections to the server (0 disables mux)")
	connCmd.AddCommand(connListCmd)
	connKillCmd.PersistentFlags().IntVar(&connIdToKill, "id", -1, "conn id to kill")
	connCmd.AddCommand(connKillCmd)
	connCmd.AddCommand(connFlushCmd)
	rootCmd.AddCommand(connCmd)
	rootCmd.AddCommand(statusCmd)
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

func startHealthServer(addr, id string, zones []string) *http.Server {
	if addr == "" {
		return nil
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"status":   "ok",
			"agent_id": id,
			"zones":    zones,
		})
	})
	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		log.NewHeader("health").Info("listening on", "addr", addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.NewHeader("health").Error("health server error", "error", err)
		}
	}()
	return srv
}

func resolveAgentPassword(cmd *cobra.Command, flagVal string) string {
	if cmd != nil && cmd.Flags().Changed("pass") {
		return flagVal
	}
	if envPass := os.Getenv("ANYWHERE_AGENT_PASSWORD"); envPass != "" {
		return envPass
	}
	return flagVal
}

func parseZones(raw string) []string {
	parts := strings.Split(raw, ",")
	seen := make(map[string]bool, len(parts))
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		z := strings.TrimSpace(p)
		if z == "" || seen[z] {
			continue
		}
		seen[z] = true
		out = append(out, z)
	}
	return out
}

func run(cmd *cobra.Command, _ []string) error {
	h := log.NewHeader("agentMain")
	zones := parseZones(zoneName)
	if len(zones) == 0 {
		return fmt.Errorf("at least one zone name is required (-z)")
	}
	sigCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithCancel(sigCtx)
	defer cancel()

	effectivePass := resolveAgentPassword(cmd, password)
	agents := make([]*agent.Agent, 0, len(zones))
	for _, z := range zones {
		id := agentId
		if len(zones) > 1 {
			id = agentId + "-" + z
		}
		a, err := agent.New(z, id, serverIp, user, effectivePass, serverPort)
		if err != nil {
			return err
		}
		if err := a.SetCredentials(certFile, keyFile, caFile, tlsServerName, tlsInsecure); err != nil {
			return err
		}
		a.SetMuxConns(muxConns)
		a.Start(ctx)
		agents = append(agents, a)
		h.Info("started agent for zone", "zone", z, "agent_id", id)
	}
	if tlsInsecure {
		h.Warnf("TLS certificate verification is disabled, do not use this in production")
	}

	pprofSrv := startPprofServer(pprofAddr)
	healthSrv := startHealthServer(healthAddr, agentId, zones)
	rpcExitChan := make(chan error, 1)
	go handler.StartRpcServer(agents[0], grpcAddress, rpcExitChan)

	select {
	case err := <-rpcExitChan:
		h.Errorf("grpc server exited unexpectedly: %v", err)
	case <-sigCtx.Done():
		h.Infof("agent exiting")
	}

	cancel()
	if healthSrv != nil {
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = healthSrv.Shutdown(shutdownCtx)
		shutdownCancel()
	}
	if pprofSrv != nil {
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = pprofSrv.Shutdown(shutdownCtx)
		shutdownCancel()
	}
	for _, a := range agents {
		a.Stop()
	}
	return nil
}
