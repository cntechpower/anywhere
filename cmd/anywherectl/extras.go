package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/cntechpower/anywhere/pkg/client"
)

func (a *cliApp) proxyListenIPCmd() *cobra.Command {
	var port int
	var listenIP string
	var dryRun bool
	cmd := &cobra.Command{
		Use:     "listen-ip [id]",
		Short:   "Change the server-side bind IP for a proxy rule (rebinds live if enabled)",
		Example: "  anywherectl proxy listen-ip 91 --ip 127.0.0.1\n  anywherectl proxy listen-ip --port 15900 --ip 0.0.0.0",
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("ip") {
				return errUsage("--ip is required (e.g. 127.0.0.1 or 0.0.0.0)")
			}
			c, _, err := a.newClient()
			if err != nil {
				return err
			}
			id, err := resolveProxyID(cmd.Context(), c, args, port)
			if err != nil {
				return err
			}
			if dryRun {
				return writeJSON(a.out, map[string]interface{}{"dry_run": true, "action": "proxy_listen_ip", "id": id, "listen_ip": listenIP})
			}
			updated, err := c.SetProxyListenIP(cmd.Context(), id, listenIP)
			if err != nil {
				return err
			}
			if a.jsonMode() {
				return writeJSON(a.out, updated)
			}
			_, err = fmt.Fprintf(a.out, "Proxy #%d listen_ip is now %s\n", updated.ID, updated.ListenIP)
			return err
		},
	}
	cmd.Flags().IntVarP(&port, "port", "p", 0, "Resolve proxy ID by remote port")
	cmd.Flags().StringVar(&listenIP, "ip", "", "Bind IP address (empty or 0.0.0.0 for all interfaces)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview change without applying")
	return cmd
}

func (a *cliApp) proxyProbeCmd() *cobra.Command {
	var port int
	cmd := &cobra.Command{
		Use:     "probe [id]",
		Short:   "Probe backend TCP reachability via the zone's healthy agent",
		Example: "  anywherectl proxy probe 91\n  anywherectl proxy probe --port 15900",
		RunE: func(cmd *cobra.Command, args []string) error {
			c, _, err := a.newClient()
			if err != nil {
				return err
			}
			id, err := resolveProxyID(cmd.Context(), c, args, port)
			if err != nil {
				return err
			}
			res, err := c.ProbeProxy(cmd.Context(), id)
			if err != nil {
				return err
			}
			if a.jsonMode() {
				return writeJSON(a.out, res)
			}
			if res.Reachable {
				_, err = fmt.Fprintf(a.out, "Proxy #%d (%s): REACHABLE via %s (%dms)\n", res.ProxyID, res.LocalAddr, res.AgentID, res.LatencyMs)
				return err
			}
			_, err = fmt.Fprintf(a.out, "Proxy #%d (%s): UNREACHABLE (%s)\n", res.ProxyID, res.LocalAddr, res.Error)
			return err
		},
	}
	cmd.Flags().IntVarP(&port, "port", "p", 0, "Resolve proxy ID by remote port")
	return cmd
}

func (a *cliApp) proxyAllowTempCmd() *cobra.Command {
	var port, ttlMinutes int
	var ip string
	var dryRun bool
	cmd := &cobra.Command{
		Use:     "allow-temp [id]",
		Short:   "Temporarily allow an IP/CIDR on a proxy rule whitelist with automatic expiration",
		Example: "  anywherectl proxy allow-temp 91 --ttl 120\n  anywherectl proxy allow-temp --port 8080 --ip 203.0.113.10 --ttl 60",
		RunE: func(cmd *cobra.Command, args []string) error {
			if ttlMinutes <= 0 {
				return errUsage("--ttl must be > 0 (minutes)")
			}
			c, _, err := a.newClient()
			if err != nil {
				return err
			}
			id, err := resolveProxyID(cmd.Context(), c, args, port)
			if err != nil {
				return err
			}
			if dryRun {
				return writeJSON(a.out, map[string]interface{}{"dry_run": true, "action": "proxy_allow_temp", "id": id, "ip": ip, "ttl_minutes": ttlMinutes})
			}
			res, err := c.GrantTempWhitelist(cmd.Context(), id, ip, ttlMinutes)
			if err != nil {
				return err
			}
			if a.jsonMode() {
				return writeJSON(a.out, res)
			}
			_, err = fmt.Fprintf(a.out, "Temporarily allowed %s on proxy #%d until %s\n", res.CIDR, res.Proxy.ID, res.ExpiresAt)
			return err
		},
	}
	cmd.Flags().IntVarP(&port, "port", "p", 0, "Resolve proxy ID by remote port")
	cmd.Flags().StringVar(&ip, "ip", "", "IP or CIDR to allow (defaults to caller's IP)")
	cmd.Flags().IntVar(&ttlMinutes, "ttl", 60, "Expiration TTL in minutes (default 60)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview change without applying")
	return cmd
}

type exportedProxyRule struct {
	UserName           string `json:"user_name"`
	ZoneName           string `json:"zone_name"`
	RemotePort         int    `json:"remote_port"`
	LocalAddr          string `json:"local_addr"`
	ListenType         string `json:"listen_type"`
	ListenIP           string `json:"listen_ip,omitempty"`
	IsWhitelistOn      bool   `json:"is_whitelist_on"`
	WhitelistIPs       string `json:"whitelist_ips,omitempty"`
	Remark             string `json:"remark,omitempty"`
	PreferP2P          bool   `json:"prefer_p2p,omitempty"`
	Compress           bool   `json:"compress,omitempty"`
	BandwidthLimitKBps int    `json:"bandwidth_limit_kbps,omitempty"`
}

func (a *cliApp) proxyExportCmd() *cobra.Command {
	var filePath string
	cmd := &cobra.Command{
		Use:     "export",
		Short:   "Export proxy rules as JSON for backup or migration",
		Example: "  anywherectl proxy export --file proxies.json",
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, _, err := a.newClient()
			if err != nil {
				return err
			}
			proxies, err := c.ListProxies(cmd.Context())
			if err != nil {
				return err
			}
			rules := make([]exportedProxyRule, 0, len(proxies))
			for _, p := range proxies {
				proto := p.ListenType
				if proto == "" {
					proto = "tcp"
				}
				rules = append(rules, exportedProxyRule{
					UserName:           p.UserName,
					ZoneName:           p.ZoneName,
					RemotePort:         int(p.RemotePort),
					LocalAddr:          p.LocalAddr,
					ListenType:         proto,
					ListenIP:           p.ListenIP,
					IsWhitelistOn:      p.IsWhitelistOn,
					WhitelistIPs:       p.WhitelistIps,
					Remark:             p.Remark,
					PreferP2P:          p.IsPreferP2P(),
					Compress:           p.IsCompress(),
					BandwidthLimitKBps: p.BandwidthLimitKBps,
				})
			}
			data, err := json.MarshalIndent(rules, "", "  ")
			if err != nil {
				return err
			}
			data = append(data, '\n')
			if filePath == "" || filePath == "-" {
				_, err = a.out.Write(data)
				return err
			}
			if err := os.WriteFile(filePath, data, 0o600); err != nil {
				return err
			}
			_, err = fmt.Fprintf(a.out, "Exported %d proxy rule(s) to %s\n", len(rules), filePath)
			return err
		},
	}
	cmd.Flags().StringVarP(&filePath, "file", "f", "", "Output JSON file path (defaults to stdout)")
	return cmd
}

func (a *cliApp) proxyImportCmd() *cobra.Command {
	var filePath string
	var dryRun bool
	cmd := &cobra.Command{
		Use:     "import",
		Short:   "Idempotently import proxy rules from an exported JSON file",
		Example: "  anywherectl proxy import --file proxies.json --dry-run",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if filePath == "" {
				return errUsage("--file is required")
			}
			raw, err := os.ReadFile(filePath)
			if err != nil {
				return err
			}
			var rules []exportedProxyRule
			if err := json.Unmarshal(raw, &rules); err != nil {
				return errUsage("invalid JSON file: %v", err)
			}
			c, _, err := a.newClient()
			if err != nil {
				return err
			}
			existing, err := c.ListProxies(cmd.Context())
			if err != nil {
				return err
			}
			seen := map[string]bool{}
			for _, p := range existing {
				seen[fmt.Sprintf("%s/%s:%d->%s", p.UserName, p.ZoneName, p.RemotePort, p.LocalAddr)] = true
			}
			created, skipped := 0, 0
			for _, r := range rules {
				key := fmt.Sprintf("%s/%s:%d->%s", r.UserName, r.ZoneName, r.RemotePort, r.LocalAddr)
				if seen[key] {
					skipped++
					continue
				}
				if !dryRun {
					proto := r.ListenType
					if proto == "" {
						proto = "tcp"
					}
					if _, err := c.AddProxy(cmd.Context(), client.AddProxyRequest{
						UserName:           r.UserName,
						ZoneName:           r.ZoneName,
						RemotePort:         r.RemotePort,
						LocalAddr:          r.LocalAddr,
						ListenType:         proto,
						ListenIP:           r.ListenIP,
						WhiteListEnable:    r.IsWhitelistOn,
						WhiteListIPs:       r.WhitelistIPs,
						Remark:             r.Remark,
						PreferP2P:          r.PreferP2P,
						Compress:           r.Compress,
						BandwidthLimitKBps: r.BandwidthLimitKBps,
					}); err != nil {
						return fmt.Errorf("import %s: %w", key, err)
					}
				}
				created++
				seen[key] = true
			}
			if a.jsonMode() {
				return writeJSON(a.out, map[string]interface{}{"dry_run": dryRun, "created": created, "skipped": skipped})
			}
			_, err = fmt.Fprintf(a.out, "Import complete (dry_run=%v): created=%d skipped=%d\n", dryRun, created, skipped)
			return err
		},
	}
	cmd.Flags().StringVarP(&filePath, "file", "f", "", "Input JSON file path (required)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview changes without applying")
	return cmd
}

func (a *cliApp) proxyCheckPortCmd() *cobra.Command {
	var port int
	var protocol, listenIP string
	cmd := &cobra.Command{
		Use:     "check-port",
		Short:   "Check if a remote port is free or suggest an available port",
		Example: "  anywherectl proxy check-port --port 8080\n  anywherectl proxy check-port --protocol udp",
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, _, err := a.newClient()
			if err != nil {
				return err
			}
			res, err := c.CheckPort(cmd.Context(), port, protocol, listenIP)
			if err != nil {
				return err
			}
			if a.jsonMode() {
				return writeJSON(a.out, res)
			}
			if port == 0 {
				_, err = fmt.Fprintf(a.out, "Suggested free %s port on %s: %d\n", strings.ToUpper(res.Protocol), res.ListenIP, res.SuggestedPort)
				return err
			}
			if res.Available {
				_, err = fmt.Fprintf(a.out, "Port %d (%s on %s): AVAILABLE\n", res.Port, strings.ToUpper(res.Protocol), res.ListenIP)
				return err
			}
			msg := fmt.Sprintf("Port %d (%s on %s): UNAVAILABLE (%s)", res.Port, strings.ToUpper(res.Protocol), res.ListenIP, res.Reason)
			if res.SuggestedPort > 0 {
				msg += fmt.Sprintf("; suggested free port: %d", res.SuggestedPort)
			}
			_, err = fmt.Fprintln(a.out, msg)
			return err
		},
	}
	cmd.Flags().IntVarP(&port, "port", "p", 0, "Remote port to check (omit or 0 to suggest a free port)")
	cmd.Flags().StringVar(&protocol, "protocol", "tcp", "Protocol: tcp or udp")
	cmd.Flags().StringVar(&listenIP, "listen-ip", "", "Optional bind IP (defaults to 0.0.0.0)")
	return cmd
}

func (a *cliApp) auditCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "audit", Short: "Inspect control-plane operation audit logs"}
	var limit int
	listCmd := &cobra.Command{
		Use:     "list",
		Short:   "List recent control-plane audit log entries",
		Example: "  anywherectl audit list --limit 50",
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, _, err := a.newClient()
			if err != nil {
				return err
			}
			items, err := c.ListAudit(cmd.Context(), limit)
			if err != nil {
				return err
			}
			if a.jsonMode() {
				return writeJSON(a.out, items)
			}
			rows := make([][]string, 0, len(items))
			for _, it := range items {
				rows = append(rows, []string{
					strconv.FormatUint(uint64(it.ID), 10),
					strings.TrimSpace(it.CreatedAt),
					it.UserName + " (" + it.AuthType + ")",
					it.Action,
					it.Target,
					it.ClientIP,
					it.Detail,
				})
			}
			return writeTable(a.out, []string{"ID", "TIME", "ACTOR", "ACTION", "TARGET", "IP", "DETAIL"}, rows)
		},
	}
	listCmd.Flags().IntVar(&limit, "limit", 50, "Maximum number of audit records to return")
	cmd.AddCommand(listCmd)
	return cmd
}
