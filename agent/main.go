package main

import (
	"context"
	"fmt"
	"os"

	"github.com/cntechpower/utils/log"
	xos "github.com/cntechpower/utils/os"

	"github.com/cntechpower/anywhere/agent/agent"
	"github.com/cntechpower/anywhere/agent/handler"
	"github.com/cntechpower/anywhere/constants"

	"github.com/spf13/cobra"
)

const (
	app = "main.anywhere-agent"
)

var serverPort int
var serverIp, agentId, user, password, certFile, keyFile, caFile string
var zoneName, version string
var tlsServerName string
var tlsInsecure bool

var grpcAddress string
var connIdToKill int
var muxConns int

func main() {
	// init log
	esAddr := os.Getenv("ES_ADDR")
	logOptions := make([]log.Option, 0)
	logOptions = append(logOptions, log.WithStd(log.OutputTypeText))
	if esAddr != "" {
		logOptions = append(logOptions, log.WithEs(app, esAddr))
	}
	log.Init(logOptions...)
	defer log.Close()

	var rootCmd = &cobra.Command{
		Use:   "anywhere --help",
		Short: "This is A Proxy Agent ",
		Long:  "anywhere agent - " + version,
		Run: func(cmd *cobra.Command, args []string) {
			if err := run(cmd, args); err != nil {
				panic(err)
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
	rootCmd.PersistentFlags().StringVarP(&serverIp, "server-ip", "s", "127.0.0.1", "anywhered server address")
	rootCmd.PersistentFlags().IntVarP(&serverPort, "server-port", "p", 1111, "anywhered server port")
	rootCmd.PersistentFlags().StringVarP(&zoneName, "zone-name", "z", "asia-shanghai", "anywhere agent group")
	rootCmd.PersistentFlags().StringVarP(&agentId, "agent-id", "i", "anywhere-agent-1", "anywhere agent id")
	rootCmd.PersistentFlags().StringVar(&grpcAddress, "grpc-address", "127.0.0.1:1110", "anywhere agent grpc address (loopback only)")
	rootCmd.PersistentFlags().StringVarP(&user, "user", "u", "none", "anywhere user")
	rootCmd.PersistentFlags().StringVarP(&password, "pass", "", "none", "anywhere password")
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
		panic(err)
	}

}

func run(_ *cobra.Command, _ []string) error {
	h := log.NewHeader("agentMain")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a, err := agent.New(zoneName, agentId, serverIp, user, password, serverPort)
	if err != nil {
		return err
	}
	if err := a.SetCredentials(certFile, keyFile, caFile, tlsServerName, tlsInsecure); err != nil {
		return err
	}
	a.SetMuxConns(muxConns)
	if tlsInsecure {
		h.Warnf("TLS certificate verification is disabled, do not use this in production")
	}
	a.Start(ctx)

	go xos.ListenTTINSignalLoop()
	serverExitChan := xos.ListenKillSignal()
	rpcExitChan := make(chan error, 1)
	go handler.StartRpcServer(a, grpcAddress, rpcExitChan)

	select {
	case err := <-rpcExitChan:
		h.Errorf("grpc server exited unexpectedly: %v", err)
	case <-serverExitChan:
		h.Infof("agent exiting")
	}

	cancel()
	a.Stop()
	return nil
}
