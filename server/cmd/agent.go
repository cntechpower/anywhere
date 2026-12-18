package cmd

import (
	"github.com/cntechpower/anywhere/server/api/rpc/handler"

	"github.com/spf13/cobra"
)

var agentCmd = &cobra.Command{
	Use:   "agent",
	Short: "agent admin interface [deprecated: prefer anywherectl]",
	Long:  `agent admin interface. Prefer anywherectl for full management capabilities.`,
}

var agentListCmd = &cobra.Command{
	Use:   "list",
	Short: "list agents",
	Long:  `list anywhere agents.`,
	RunE: func(_ *cobra.Command, _ []string) error {
		return handler.ListAgent()
	},
}

func Agent() *cobra.Command {
	agentCmd.AddCommand(agentListCmd)
	return agentCmd
}
