package cmd

import (
	"github.com/cntechpower/anywhere/server/api/rpc/handler"

	"github.com/spf13/cobra"
)

var connIdToKill int

var connCmd = &cobra.Command{
	Use:   "conn",
	Short: "conn admin interface [deprecated: prefer anywherectl]",
	Long:  `conn admin interface. Prefer anywherectl for full management capabilities.`,
}

var connListCmd = &cobra.Command{
	Use:   "list",
	Short: "list conns",
	Long:  `list anywhere conns.`,
	RunE: func(_ *cobra.Command, _ []string) error {
		return handler.ListConns("")
	},
}

var connKillCmd = &cobra.Command{
	Use:   "kill",
	Short: "kill conn",
	Long:  `kill anywhere conn.`,
	RunE: func(_ *cobra.Command, _ []string) error {
		return handler.KillConn(int64(connIdToKill))
	},
}

var connFlushCmd = &cobra.Command{
	Use:   "flush",
	Short: "flush conn",
	Long:  `flush anywhere conn.`,
	RunE: func(_ *cobra.Command, _ []string) error {
		return handler.FlushConnections()
	},
}

func Conn() *cobra.Command {
	connCmd.AddCommand(connListCmd)
	connKillCmd.PersistentFlags().IntVar(&connIdToKill, "conn-id", -1, "conn id to kill")
	connCmd.AddCommand(connKillCmd)
	connCmd.AddCommand(connFlushCmd)
	return connCmd
}
