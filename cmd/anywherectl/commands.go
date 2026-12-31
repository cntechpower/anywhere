package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/cntechpower/anywhere/pkg/authsig"
	"github.com/cntechpower/anywhere/pkg/client"
)

const agentHealthyWindow = 30 * time.Second

type cliApp struct {
	out        io.Writer
	errOut     io.Writer
	configPath string

	server         string
	keyID          string
	privateKeyFile string
	token          string
	caCert         string
	insecure       bool
	output         string
}

func (a *cliApp) jsonMode() bool {
	return useJSON(a.output, a.out)
}

func (a *cliApp) newClient() (*client.Client, *SavedConfig, error) {
	saved, err := loadSavedConfig(a.configPath)
	if err != nil {
		return nil, nil, err
	}
	serverURL := firstNonEmpty(a.server, os.Getenv("ANYWHERE_SERVER"), saved.Server)
	keyID := firstNonEmpty(a.keyID, os.Getenv("ANYWHERE_KEY_ID"), saved.KeyID)
	privKeyInline := strings.TrimSpace(os.Getenv("ANYWHERE_PRIVATE_KEY"))
	privKeyFile := firstNonEmpty(a.privateKeyFile, os.Getenv("ANYWHERE_PRIVATE_KEY_FILE"), saved.PrivateKeyFile)
	token := firstNonEmpty(a.token, os.Getenv("ANYWHERE_TOKEN"), saved.Token)
	caCert := firstNonEmpty(a.caCert, os.Getenv("ANYWHERE_CA_CERT"), saved.CACert)
	insecure := a.insecure
	if !insecure {
		if v, set := envBool("ANYWHERE_INSECURE"); set {
			insecure = v
		} else {
			insecure = saved.Insecure
		}
	}
	if serverURL == "" {
		return nil, saved, errUsage("server URL not configured; pass --server, set ANYWHERE_SERVER, or run `anywherectl auth login`")
	}
	if keyID == "" && token != "" && isPlainRemoteHTTP(serverURL) {
		_, _ = fmt.Fprintln(a.errOut, "WARNING: sending static Bearer token over plain HTTP; consider Ed25519 signing (`anywherectl auth keygen`) or HTTPS")
	}
	c, err := client.New(client.Options{
		BaseURL:        serverURL,
		KeyID:          keyID,
		PrivateKey:     privKeyInline,
		PrivateKeyFile: privKeyFile,
		Token:          token,
		Cookie:         saved.Cookie,
		CACertFile:     caCert,
		Insecure:       insecure,
	})
	if err != nil {
		return nil, saved, errUsage("%v", err)
	}
	return c, saved, nil
}

func isPlainRemoteHTTP(rawURL string) bool {
	if !strings.HasPrefix(strings.ToLower(rawURL), "http://") {
		return false
	}
	host := strings.TrimPrefix(strings.ToLower(rawURL), "http://")
	if idx := strings.IndexByte(host, '/'); idx >= 0 {
		host = host[:idx]
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return host != "localhost" && host != "127.0.0.1" && host != "::1"
}

func (a *cliApp) resolveUser(ctx context.Context, c *client.Client, saved *SavedConfig, flagUser string) (string, error) {
	if flagUser != "" {
		return flagUser, nil
	}
	if who, err := c.WhoAmI(ctx); err == nil && who.UserName != "" {
		return who.UserName, nil
	}
	if saved != nil && saved.UserName != "" {
		return saved.UserName, nil
	}
	return "", errUsage("unable to infer user_name; pass --user explicitly")
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func isAgentHealthy(a client.Agent, now time.Time) bool {
	if a.LastAckRcv == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339, a.LastAckRcv)
	if err != nil {
		t, err = time.ParseInLocation("2006-01-02 15:04:05.000", a.LastAckRcv, time.Local)
		if err != nil {
			return false
		}
	}
	return now.Sub(t) < agentHealthyWindow
}

func formatCIDRForIP(ip string) string {
	parsed := net.ParseIP(strings.TrimSpace(ip))
	if parsed != nil && parsed.To4() == nil {
		return parsed.String() + "/128"
	}
	return strings.TrimSpace(ip) + "/32"
}

func appendCIDR(existing, cidr string) string {
	existing = strings.TrimSpace(existing)
	if existing == "" {
		return cidr
	}
	for _, item := range strings.Split(existing, ",") {
		if strings.TrimSpace(item) == cidr {
			return existing
		}
	}
	return strings.TrimRight(existing, ", ") + "," + cidr
}

func newRootCmd(out, errOut io.Writer, configPath string) (*cobra.Command, *cliApp) {
	if configPath == "" {
		configPath = defaultConfigPath()
	}
	app := &cliApp{
		out:        out,
		errOut:     errOut,
		configPath: configPath,
	}

	root := &cobra.Command{
		Use:           "anywherectl",
		Short:         "CLI for managing Anywhere tunnels (human and AI-agent friendly)",
		Long:          "anywherectl talks to an Anywhere server over HTTP(S). Outputs JSON automatically when stdout is not a TTY.",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetOut(out)
	root.SetErr(errOut)

	root.PersistentFlags().StringVar(&app.server, "server", "", "Anywhere server base URL (env: ANYWHERE_SERVER)")
	root.PersistentFlags().StringVar(&app.keyID, "key-id", "", "Ed25519 API key ID for signed requests (env: ANYWHERE_KEY_ID)")
	root.PersistentFlags().StringVar(&app.privateKeyFile, "private-key", "", "Path to Ed25519 private key file (env: ANYWHERE_PRIVATE_KEY_FILE)")
	root.PersistentFlags().StringVar(&app.token, "token", "", "Bearer API token (env: ANYWHERE_TOKEN)")
	root.PersistentFlags().StringVar(&app.caCert, "ca", "", "CA certificate path for TLS verification (env: ANYWHERE_CA_CERT)")
	root.PersistentFlags().BoolVar(&app.insecure, "insecure", false, "Skip TLS certificate verification (env: ANYWHERE_INSECURE)")
	root.PersistentFlags().StringVarP(&app.output, "output", "o", "", "Output format: json|table (default: table on TTY, json otherwise)")

	root.AddCommand(
		app.authCmd(),
		app.summaryCmd(),
		app.zoneCmd(),
		app.agentCmd(),
		app.proxyCmd(),
		app.connectCmd(),
		app.connCmd(),
		app.whitelistCmd(),
		app.auditCmd(),
		app.diagnoseCmd(),
	)
	return root, app
}

// ---- auth ----

func (a *cliApp) authCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "auth",
		Short: "Authenticate and inspect current credentials",
	}

	var user, pass, otp, saveToken string
	loginCmd := &cobra.Command{
		Use:   "login",
		Short: "Save server URL and credentials (Ed25519 key, Bearer token, or username/password)",
		Example: "  anywherectl auth login --server http://example.com:1114 --key-id ai-agent --private-key ~/.config/anywhere/ai-agent.key\n" +
			"  anywherectl auth login --server https://example.com:1114 --api-token <api-token>\n" +
			"  anywherectl auth login --server https://example.com:1114 --user admin --pass <password> [--otp 123456]",
		RunE: func(cmd *cobra.Command, _ []string) error {
			saved, err := loadSavedConfig(a.configPath)
			if err != nil {
				return err
			}
			serverURL := firstNonEmpty(a.server, os.Getenv("ANYWHERE_SERVER"), saved.Server)
			if serverURL == "" {
				return errUsage("--server is required")
			}
			caCert := firstNonEmpty(a.caCert, os.Getenv("ANYWHERE_CA_CERT"), saved.CACert)
			keyID := firstNonEmpty(a.keyID, os.Getenv("ANYWHERE_KEY_ID"))
			privKeyFile := firstNonEmpty(a.privateKeyFile, os.Getenv("ANYWHERE_PRIVATE_KEY_FILE"))
			tok := firstNonEmpty(saveToken, a.token, os.Getenv("ANYWHERE_TOKEN"))

			if keyID != "" || privKeyFile != "" {
				if keyID == "" || privKeyFile == "" {
					return errUsage("both --key-id and --private-key are required for Ed25519 authentication")
				}
				absKeyPath, err := filepath.Abs(privKeyFile)
				if err != nil {
					return err
				}
				c, err := client.New(client.Options{
					BaseURL:        serverURL,
					KeyID:          keyID,
					PrivateKeyFile: absKeyPath,
					CACertFile:     caCert,
					Insecure:       a.insecure,
				})
				if err != nil {
					return errUsage("%v", err)
				}
				who, err := c.WhoAmI(cmd.Context())
				if err != nil {
					return err
				}
				cfg := &SavedConfig{
					Server:         serverURL,
					KeyID:          keyID,
					PrivateKeyFile: absKeyPath,
					UserName:       who.UserName,
					CACert:         caCert,
					Insecure:       a.insecure,
				}
				if err := saveConfig(a.configPath, cfg); err != nil {
					return err
				}
				if a.jsonMode() {
					return writeJSON(a.out, map[string]interface{}{
						"status":           "ok",
						"server":           serverURL,
						"key_id":           keyID,
						"private_key_file": absKeyPath,
						"user_name":        who.UserName,
						"is_admin":         who.IsAdmin,
						"read_only":        who.ReadOnly,
						"auth_type":        "ed25519",
					})
				}
				_, err = fmt.Fprintf(a.out, "Authenticated to %s as %s (ed25519 key %q, read_only=%v)\n", serverURL, who.UserName, keyID, who.ReadOnly)
				return err
			}

			if tok != "" {
				c, err := client.New(client.Options{
					BaseURL:    serverURL,
					Token:      tok,
					CACertFile: caCert,
					Insecure:   a.insecure,
				})
				if err != nil {
					return errUsage("%v", err)
				}
				who, err := c.WhoAmI(cmd.Context())
				if err != nil {
					return err
				}
				cfg := &SavedConfig{
					Server:   serverURL,
					Token:    tok,
					UserName: who.UserName,
					CACert:   caCert,
					Insecure: a.insecure,
				}
				if err := saveConfig(a.configPath, cfg); err != nil {
					return err
				}
				if a.jsonMode() {
					return writeJSON(a.out, map[string]interface{}{
						"status":    "ok",
						"server":    serverURL,
						"user_name": who.UserName,
						"is_admin":  who.IsAdmin,
						"read_only": who.ReadOnly,
						"auth_type": "token",
					})
				}
				_, err = fmt.Fprintf(a.out, "Authenticated to %s as %s (token, read_only=%v)\n", serverURL, who.UserName, who.ReadOnly)
				return err
			}

			if user == "" || pass == "" {
				return errUsage("provide --token or both --user and --pass")
			}
			c, err := client.New(client.Options{
				BaseURL:    serverURL,
				CACertFile: caCert,
				Insecure:   a.insecure,
			})
			if err != nil {
				return errUsage("%v", err)
			}
			cookie, err := c.Login(cmd.Context(), user, pass, otp)
			if err != nil {
				return err
			}
			cfg := &SavedConfig{
				Server:   serverURL,
				Cookie:   cookie,
				UserName: user,
				CACert:   caCert,
				Insecure: a.insecure,
			}
			if err := saveConfig(a.configPath, cfg); err != nil {
				return err
			}
			if a.jsonMode() {
				return writeJSON(a.out, map[string]interface{}{
					"status":    "ok",
					"server":    serverURL,
					"user_name": user,
					"auth_type": "session",
				})
			}
			_, err = fmt.Fprintf(a.out, "Logged in to %s as %s\n", serverURL, user)
			return err
		},
	}
	loginCmd.Flags().StringVarP(&user, "user", "u", "", "Username")
	loginCmd.Flags().StringVar(&pass, "pass", "", "Password")
	loginCmd.Flags().StringVar(&otp, "otp", "", "6-digit TOTP code (when OTP is enabled)")
	loginCmd.Flags().StringVar(&saveToken, "api-token", "", "Static Bearer API token to verify and save")

	whoamiCmd := &cobra.Command{
		Use:   "whoami",
		Short: "Verify authentication and print current user identity and permissions",
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, _, err := a.newClient()
			if err != nil {
				return err
			}
			who, err := c.WhoAmI(cmd.Context())
			if err != nil {
				return err
			}
			if a.jsonMode() {
				return writeJSON(a.out, who)
			}
			return writeTable(a.out, []string{"USER", "ADMIN", "READ_ONLY", "AUTH_TYPE"}, [][]string{{
				who.UserName,
				strconv.FormatBool(who.IsAdmin),
				strconv.FormatBool(who.ReadOnly),
				who.AuthType,
			}})
		},
	}

	logoutCmd := &cobra.Command{
		Use:   "logout",
		Short: "Remove saved credentials from local config",
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := os.Remove(a.configPath); err != nil && !os.IsNotExist(err) {
				return err
			}
			if a.jsonMode() {
				return writeJSON(a.out, map[string]string{"status": "logged_out"})
			}
			_, err := fmt.Fprintln(a.out, "Credentials removed")
			return err
		},
	}

	var keygenID, keygenOut, keygenUser string
	var keygenReadOnly bool
	keygenCmd := &cobra.Command{
		Use:     "keygen",
		Short:   "Generate an Ed25519 keypair for asymmetric request signing (safe over HTTP)",
		Example: "  anywherectl auth keygen --id ai-agent --user admin --read-only",
		RunE: func(_ *cobra.Command, _ []string) error {
			if keygenID == "" {
				keygenID = "anywherectl"
			}
			if keygenUser == "" {
				keygenUser = "admin"
			}
			outPath := keygenOut
			if outPath == "" {
				outPath = filepath.Join(filepath.Dir(a.configPath), keygenID+".key")
			}
			pub, priv, err := authsig.GenerateKeyPair()
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(outPath), 0o700); err != nil {
				return err
			}
			if err := os.WriteFile(outPath, []byte(authsig.FormatPrivateKey(priv)+"\n"), 0o600); err != nil {
				return err
			}
			pubStr := authsig.FormatPublicKey(pub)
			snippet := map[string]interface{}{
				"id":         keygenID,
				"public_key": pubStr,
				"user_name":  keygenUser,
				"read_only":  keygenReadOnly,
			}
			if a.jsonMode() {
				return writeJSON(a.out, map[string]interface{}{
					"key_id":                keygenID,
					"private_key_file":      outPath,
					"public_key":            pubStr,
					"server_config_snippet": snippet,
				})
			}
			_, _ = fmt.Fprintf(a.out, "Private key written to %s (mode 0600, keep secret)\n", outPath)
			_, _ = fmt.Fprintf(a.out, "Public key: %s\n\nAdd this entry under user_config.api_keys in anywhered.json:\n", pubStr)
			return writeJSON(a.out, snippet)
		},
	}
	keygenCmd.Flags().StringVar(&keygenID, "id", "anywherectl", "Key ID to register on the server")
	keygenCmd.Flags().StringVar(&keygenOut, "out", "", "Output path for private key (default: ~/.config/anywhere/<id>.key)")
	keygenCmd.Flags().StringVarP(&keygenUser, "user", "u", "admin", "Server username to bind in the config snippet")
	keygenCmd.Flags().BoolVar(&keygenReadOnly, "read-only", false, "Mark key as read-only in the config snippet")

	cmd.AddCommand(loginCmd, keygenCmd, whoamiCmd, logoutCmd)
	return cmd
}

// ---- summary ----

func (a *cliApp) summaryCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "summary",
		Short: "Show server summary statistics and top-10 rankings",
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, _, err := a.newClient()
			if err != nil {
				return err
			}
			s, err := c.Summary(cmd.Context())
			if err != nil {
				return err
			}
			if a.jsonMode() {
				return writeJSON(a.out, s)
			}
			return writeTable(a.out, []string{"METRIC", "VALUE"}, [][]string{
				{"Agents", strconv.FormatInt(s.AgentTotalCount, 10)},
				{"Proxy Configs", strconv.FormatInt(s.ProxyConfigTotalCount, 10)},
				{"Active Connections", strconv.FormatInt(s.CurrentProxyConnectionCount, 10)},
				{"Total Connections", strconv.FormatInt(s.ProxyConnectTotalCount, 10)},
				{"Rejected Connections", strconv.FormatInt(s.ProxyConnectRejectCount, 10)},
				{"Total Flow (bytes)", strconv.FormatInt(s.NetworkFlowTotalCountInBytes, 10)},
			})
		},
	}
}

// ---- zone ----

func (a *cliApp) zoneCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "zone", Short: "Inspect zones"}
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List available zones and online agent counts",
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, _, err := a.newClient()
			if err != nil {
				return err
			}
			zones, err := c.ListZones(cmd.Context())
			if err != nil {
				return err
			}
			if a.jsonMode() {
				return writeJSON(a.out, zones)
			}
			rows := make([][]string, 0, len(zones))
			for _, z := range zones {
				rows = append(rows, []string{z.UserName, z.ZoneName, strconv.FormatInt(z.AgentCount, 10)})
			}
			return writeTable(a.out, []string{"USER", "ZONE", "AGENTS"}, rows)
		},
	}
	cmd.AddCommand(listCmd)
	return cmd
}

// ---- agent ----

type agentView struct {
	client.Agent
	Healthy bool `json:"healthy"`
}

func (a *cliApp) agentCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "agent", Short: "Inspect connected agents"}
	var zoneFilter string
	var onlyUnhealthy bool
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List connected agents and their heartbeat health",
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, _, err := a.newClient()
			if err != nil {
				return err
			}
			agents, err := c.ListAgents(cmd.Context())
			if err != nil {
				return err
			}
			now := time.Now()
			views := make([]agentView, 0, len(agents))
			for _, ag := range agents {
				if zoneFilter != "" && ag.ZoneName != zoneFilter {
					continue
				}
				healthy := isAgentHealthy(ag, now)
				if onlyUnhealthy && healthy {
					continue
				}
				views = append(views, agentView{Agent: ag, Healthy: healthy})
			}
			if a.jsonMode() {
				return writeJSON(a.out, views)
			}
			rows := make([][]string, 0, len(views))
			for _, v := range views {
				status := "healthy"
				if !v.Healthy {
					status = "stale"
				}
				rows = append(rows, []string{v.UserName, v.ZoneName, v.AgentID, v.AgentAdminAddr, status, v.LastAckRcv})
			}
			return writeTable(a.out, []string{"USER", "ZONE", "AGENT_ID", "ADDR", "STATUS", "LAST_ACK_RCV"}, rows)
		},
	}
	listCmd.Flags().StringVarP(&zoneFilter, "zone", "z", "", "Filter by zone name")
	listCmd.Flags().BoolVar(&onlyUnhealthy, "unhealthy", false, "Only show agents with stale heartbeats")
	cmd.AddCommand(listCmd)
	return cmd
}

// ---- proxy ----

func (a *cliApp) proxyCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "proxy", Short: "Manage TCP/UDP proxy rules"}

	var listZone, listProto string
	var listPort int
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List proxy configurations",
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, _, err := a.newClient()
			if err != nil {
				return err
			}
			items, err := c.ListProxies(cmd.Context())
			if err != nil {
				return err
			}
			filtered := make([]client.ProxyConfig, 0, len(items))
			for _, p := range items {
				if listZone != "" && p.ZoneName != listZone {
					continue
				}
				if listPort > 0 && int(p.RemotePort) != listPort {
					continue
				}
				proto := p.ListenType
				if proto == "" {
					proto = "tcp"
				}
				if listProto != "" && !strings.EqualFold(proto, listProto) {
					continue
				}
				filtered = append(filtered, p)
			}
			if a.jsonMode() {
				return writeJSON(a.out, filtered)
			}
			rows := make([][]string, 0, len(filtered))
			for _, p := range filtered {
				proto := p.ListenType
				if proto == "" {
					proto = "tcp"
				}
				wl := "off"
				if p.IsWhitelistOn {
					wl = "on (" + p.WhitelistIps + ")"
				}
				status := "enabled"
				if !p.IsEnabled() {
					status = "paused"
				}
				p2pMode := "off"
				if p.IsPreferP2P() {
					p2pMode = "prefer"
				}
				compMode := "off"
				if p.IsCompress() {
					compMode = "snappy"
				}
				limitStr := "unlimited"
				if p.BandwidthLimitKBps > 0 {
					limitStr = strconv.Itoa(p.BandwidthLimitKBps) + "KiB/s"
				}
				rows = append(rows, []string{
					strconv.FormatInt(p.ID, 10),
					p.UserName + "/" + p.ZoneName,
					strings.ToUpper(proto),
					strconv.FormatInt(p.RemotePort, 10),
					p.LocalAddr,
					status,
					p2pMode,
					compMode,
					limitStr,
					wl,
					strconv.FormatInt(p.ProxyConnectCount, 10),
					strconv.FormatInt(p.ProxyConnectRejectCount, 10),
					p.Remark,
				})
			}
			return writeTable(a.out, []string{"ID", "OWNER/ZONE", "PROTO", "PORT", "TARGET", "STATUS", "P2P", "COMP", "LIMIT", "WHITELIST", "CONNS", "REJECTS", "REMARK"}, rows)
		},
	}
	listCmd.Flags().StringVarP(&listZone, "zone", "z", "", "Filter by zone name")
	listCmd.Flags().IntVarP(&listPort, "port", "p", 0, "Filter by remote port")
	listCmd.Flags().StringVar(&listProto, "protocol", "", "Filter by protocol (tcp|udp)")

	var addUser, addZone, addTarget, addProto, addWL, addRemark, addListenIP string
	var addPort, addLimitKBps int
	var addWLEnable, addAllowMyIP, addIfNotExists, addPreferP2P, addCompress, addDryRun bool
	addCmd := &cobra.Command{
		Use:     "add",
		Short:   "Create a new TCP/UDP proxy rule",
		Example: "  anywherectl proxy add --zone asia-shanghai --port 8080 --target 127.0.0.1:80\n  anywherectl proxy add --zone home --port 51820 --target 10.0.0.2:51820 --protocol udp --allow-my-ip",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if addZone == "" || addPort <= 0 || addTarget == "" {
				return errUsage("--zone, --port, and --target are required")
			}
			if addProto != "tcp" && addProto != "udp" {
				return errUsage("--protocol must be tcp or udp")
			}
			c, saved, err := a.newClient()
			if err != nil {
				return err
			}
			userName, err := a.resolveUser(cmd.Context(), c, saved, addUser)
			if err != nil {
				return err
			}
			wl := addWL
			wlOn := addWLEnable || wl != "" || addAllowMyIP
			if addAllowMyIP {
				myIP, err := c.SupportIP(cmd.Context())
				if err != nil {
					return err
				}
				wl = appendCIDR(wl, formatCIDRForIP(myIP))
			}
			req := client.AddProxyRequest{
				UserName:        userName,
				ZoneName:        addZone,
				RemotePort:      addPort,
				LocalAddr:       addTarget,
				WhiteListEnable: wlOn,
				WhiteListIPs:    wl,
				ListenType:      addProto,
				ListenIP:        addListenIP,
				Remark:          addRemark,
				PreferP2P:          addPreferP2P,
				Compress:           addCompress,
				BandwidthLimitKBps: addLimitKBps,
			}
			if addDryRun {
				return writeJSON(a.out, map[string]interface{}{"dry_run": true, "action": "proxy_add", "request": req})
			}
			if addIfNotExists {
				existing, err := c.ListProxies(cmd.Context())
				if err != nil {
					return err
				}
				for _, p := range existing {
					if p.UserName == userName && p.ZoneName == addZone && int(p.RemotePort) == addPort && p.LocalAddr == addTarget {
						if a.jsonMode() {
							return writeJSON(a.out, p)
						}
						_, err = fmt.Fprintf(a.out, "Proxy #%d already exists (:%d -> %s)\n", p.ID, p.RemotePort, p.LocalAddr)
						return err
					}
				}
			}
			created, err := c.AddProxy(cmd.Context(), req)
			if err != nil {
				return err
			}
			if a.jsonMode() {
				return writeJSON(a.out, created)
			}
			_, err = fmt.Fprintf(a.out, "Created proxy #%d (%s :%d -> %s in %s/%s)\n",
				created.ID, strings.ToUpper(addProto), created.RemotePort, created.LocalAddr, created.UserName, created.ZoneName)
			return err
		},
	}
	addCmd.Flags().StringVarP(&addUser, "user", "u", "", "Owner username (defaults to authenticated user)")
	addCmd.Flags().StringVarP(&addZone, "zone", "z", "", "Target zone name (required)")
	addCmd.Flags().IntVarP(&addPort, "port", "p", 0, "Public remote port on server (required)")
	addCmd.Flags().StringVarP(&addTarget, "target", "t", "", "Internal target host:port (required)")
	addCmd.Flags().StringVar(&addProto, "protocol", "tcp", "Protocol: tcp or udp")
	addCmd.Flags().StringVar(&addListenIP, "listen-ip", "", "Optional server bind IP (e.g. 127.0.0.1 for SSH-only tunnels; default 0.0.0.0)")
	addCmd.Flags().BoolVar(&addWLEnable, "whitelist-enable", false, "Enable IP whitelist")
	addCmd.Flags().StringVar(&addWL, "whitelist", "", "Comma-separated allowed CIDRs (implies --whitelist-enable)")
	addCmd.Flags().StringVar(&addRemark, "remark", "", "Optional note/description for this proxy rule")
	addCmd.Flags().BoolVar(&addPreferP2P, "prefer-p2p", false, "Prefer UDP P2P hole punching before relay fallback")
	addCmd.Flags().BoolVar(&addCompress, "compress", false, "Enable per-rule Snappy stream compression (default false)")
	addCmd.Flags().IntVar(&addLimitKBps, "rate-limit", 0, "Optional TCP throughput cap in KiB/s (0 = unlimited)")
	addCmd.Flags().BoolVar(&addAllowMyIP, "allow-my-ip", false, "Automatically append caller's public IP CIDR to whitelist")
	addCmd.Flags().BoolVar(&addIfNotExists, "if-not-exists", false, "Return existing proxy instead of failing when already configured")
	addCmd.Flags().BoolVar(&addDryRun, "dry-run", false, "Preview request without applying")

	var updUser, updZone, updTarget, updWL, updRemark string
	var updPort int
	var updWLEnable, updAllowMyIP, updDryRun bool
	updateCmd := &cobra.Command{
		Use:   "update",
		Short: "Update IP whitelist settings for an existing proxy rule",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if updZone == "" || updPort <= 0 || updTarget == "" {
				return errUsage("--zone, --port, and --target are required")
			}
			c, saved, err := a.newClient()
			if err != nil {
				return err
			}
			userName, err := a.resolveUser(cmd.Context(), c, saved, updUser)
			if err != nil {
				return err
			}
			wl := updWL
			if updAllowMyIP {
				myIP, err := c.SupportIP(cmd.Context())
				if err != nil {
					return err
				}
				wl = appendCIDR(wl, formatCIDRForIP(myIP))
			}
			req := client.UpdateProxyRequest{
				UserName:        userName,
				ZoneName:        updZone,
				RemotePort:      updPort,
				LocalAddr:       updTarget,
				WhiteListEnable: updWLEnable,
				WhiteListIPs:    wl,
				Remark:          updRemark,
			}
			if updDryRun {
				return writeJSON(a.out, map[string]interface{}{"dry_run": true, "action": "proxy_update", "request": req})
			}
			updated, err := c.UpdateProxy(cmd.Context(), req)
			if err != nil {
				return err
			}
			if a.jsonMode() {
				return writeJSON(a.out, updated)
			}
			_, err = fmt.Fprintf(a.out, "Updated whitelist for :%d -> %s (enabled=%v, cidrs=%q)\n", updPort, updTarget, updWLEnable, wl)
			return err
		},
	}
	updateCmd.Flags().StringVarP(&updUser, "user", "u", "", "Owner username (defaults to authenticated user)")
	updateCmd.Flags().StringVarP(&updZone, "zone", "z", "", "Target zone name (required)")
	updateCmd.Flags().IntVarP(&updPort, "port", "p", 0, "Public remote port (required)")
	updateCmd.Flags().StringVarP(&updTarget, "target", "t", "", "Internal target host:port (required)")
	updateCmd.Flags().BoolVar(&updWLEnable, "whitelist-enable", false, "Enable or disable IP whitelist")
	updateCmd.Flags().StringVar(&updWL, "whitelist", "", "Comma-separated allowed CIDRs")
	updateCmd.Flags().StringVar(&updRemark, "remark", "", "Optional note/description for this proxy rule")
	updateCmd.Flags().BoolVar(&updAllowMyIP, "allow-my-ip", false, "Append caller's public IP CIDR to whitelist")
	updateCmd.Flags().BoolVar(&updDryRun, "dry-run", false, "Preview request without applying")

	var togglePort int
	var toggleEnabled, toggleDryRun bool
	toggleCmd := &cobra.Command{
		Use:     "toggle [id]",
		Short:   "Enable or pause a proxy rule by ID or --port",
		Example: "  anywherectl proxy toggle 12 --enabled=false\n  anywherectl proxy toggle --port 8080 --enabled=true",
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("enabled") {
				return errUsage("--enabled=true|false is required")
			}
			c, _, err := a.newClient()
			if err != nil {
				return err
			}
			id, err := resolveProxyID(cmd.Context(), c, args, togglePort)
			if err != nil {
				return err
			}
			if toggleDryRun {
				return writeJSON(a.out, map[string]interface{}{"dry_run": true, "action": "proxy_toggle", "id": id, "enabled": toggleEnabled})
			}
			updated, err := c.ToggleProxy(cmd.Context(), id, toggleEnabled)
			if err != nil {
				return err
			}
			if a.jsonMode() {
				return writeJSON(a.out, updated)
			}
			state := "enabled"
			if !updated.IsEnabled() {
				state = "paused"
			}
			_, err = fmt.Fprintf(a.out, "Proxy #%d is now %s\n", updated.ID, state)
			return err
		},
	}
	toggleCmd.Flags().IntVarP(&togglePort, "port", "p", 0, "Resolve proxy ID by remote port")
	toggleCmd.Flags().BoolVar(&toggleEnabled, "enabled", true, "Set rule state: true (enabled) or false (paused)")
	toggleCmd.Flags().BoolVar(&toggleDryRun, "dry-run", false, "Preview toggle without applying")

	var remarkPort int
	var remarkText string
	var remarkDryRun bool
	remarkCmd := &cobra.Command{
		Use:     "remark [id]",
		Short:   "Set or clear the remark for a proxy rule by ID or --port",
		Example: "  anywherectl proxy remark 12 --remark \"home VNC\"\n  anywherectl proxy remark --port 8080 --remark \"dev api\"",
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("remark") {
				return errUsage("--remark is required (use --remark=\"\" to clear)")
			}
			c, _, err := a.newClient()
			if err != nil {
				return err
			}
			id, err := resolveProxyID(cmd.Context(), c, args, remarkPort)
			if err != nil {
				return err
			}
			if remarkDryRun {
				return writeJSON(a.out, map[string]interface{}{"dry_run": true, "action": "proxy_remark", "id": id, "remark": remarkText})
			}
			updated, err := c.UpdateProxyRemark(cmd.Context(), id, remarkText)
			if err != nil {
				return err
			}
			if a.jsonMode() {
				return writeJSON(a.out, updated)
			}
			_, err = fmt.Fprintf(a.out, "Updated remark for proxy #%d: %q\n", updated.ID, updated.Remark)
			return err
		},
	}
	remarkCmd.Flags().IntVarP(&remarkPort, "port", "p", 0, "Resolve proxy ID by remote port")
	remarkCmd.Flags().StringVar(&remarkText, "remark", "", "Remark text (empty string clears it)")
	remarkCmd.Flags().BoolVar(&remarkDryRun, "dry-run", false, "Preview remark update without applying")

	var delPort int
	var delDryRun bool
	deleteCmd := &cobra.Command{
		Use:     "delete [id]",
		Short:   "Delete a proxy rule by ID or --port",
		Example: "  anywherectl proxy delete 12\n  anywherectl proxy delete --port 8080",
		RunE: func(cmd *cobra.Command, args []string) error {
			c, _, err := a.newClient()
			if err != nil {
				return err
			}
			id, err := resolveProxyID(cmd.Context(), c, args, delPort)
			if err != nil {
				return err
			}

			if delDryRun {
				return writeJSON(a.out, map[string]interface{}{"dry_run": true, "action": "proxy_delete", "id": id})
			}
			if err := c.DeleteProxy(cmd.Context(), id); err != nil {
				return err
			}
			if a.jsonMode() {
				return writeJSON(a.out, map[string]interface{}{"status": "deleted", "id": id})
			}
			_, err = fmt.Fprintf(a.out, "Deleted proxy #%d\n", id)
			return err
		},
	}
	deleteCmd.Flags().IntVarP(&delPort, "port", "p", 0, "Resolve proxy ID by remote port")
	deleteCmd.Flags().BoolVar(&delDryRun, "dry-run", false, "Preview deletion without applying")

	var p2pPort int
	var p2pEnabled, p2pDryRun bool
	p2pCmd := &cobra.Command{
		Use:     "p2p [id]",
		Short:   "Enable or disable P2P hole-punching preference for a proxy rule",
		Example: "  anywherectl proxy p2p 12 --enabled=true\n  anywherectl proxy p2p --port 8080 --enabled=false",
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("enabled") {
				return errUsage("--enabled=true|false is required")
			}
			c, _, err := a.newClient()
			if err != nil {
				return err
			}
			id, err := resolveProxyID(cmd.Context(), c, args, p2pPort)
			if err != nil {
				return err
			}
			if p2pDryRun {
				return writeJSON(a.out, map[string]interface{}{"dry_run": true, "action": "proxy_p2p", "id": id, "prefer_p2p": p2pEnabled})
			}
			updated, err := c.SetProxyPreferP2P(cmd.Context(), id, p2pEnabled)
			if err != nil {
				return err
			}
			if a.jsonMode() {
				return writeJSON(a.out, updated)
			}
			_, err = fmt.Fprintf(a.out, "Proxy #%d prefer_p2p is now %v\n", updated.ID, updated.IsPreferP2P())
			return err
		},
	}
	p2pCmd.Flags().IntVarP(&p2pPort, "port", "p", 0, "Resolve proxy ID by remote port")
	p2pCmd.Flags().BoolVar(&p2pEnabled, "enabled", false, "Prefer P2P hole punching: true or false (default false)")
	p2pCmd.Flags().BoolVar(&p2pDryRun, "dry-run", false, "Preview change without applying")

	var compPort int
	var compEnabled, compDryRun bool
	compressCmd := &cobra.Command{
		Use:     "compress [id]",
		Short:   "Enable or disable Snappy stream compression for a proxy rule",
		Example: "  anywherectl proxy compress 12 --enabled=true\n  anywherectl proxy compress --port 8080 --enabled=false",
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("enabled") {
				return errUsage("--enabled=true|false is required")
			}
			c, _, err := a.newClient()
			if err != nil {
				return err
			}
			id, err := resolveProxyID(cmd.Context(), c, args, compPort)
			if err != nil {
				return err
			}
			if compDryRun {
				return writeJSON(a.out, map[string]interface{}{"dry_run": true, "action": "proxy_compress", "id": id, "compress": compEnabled})
			}
			updated, err := c.SetProxyCompress(cmd.Context(), id, compEnabled)
			if err != nil {
				return err
			}
			if a.jsonMode() {
				return writeJSON(a.out, updated)
			}
			_, err = fmt.Fprintf(a.out, "Proxy #%d compress is now %v\n", updated.ID, updated.IsCompress())
			return err
		},
	}
	compressCmd.Flags().IntVarP(&compPort, "port", "p", 0, "Resolve proxy ID by remote port")
	compressCmd.Flags().BoolVar(&compEnabled, "enabled", false, "Enable Snappy compression: true or false (default false)")
	compressCmd.Flags().BoolVar(&compDryRun, "dry-run", false, "Preview change without applying")

	var rlPort, rlKBps int
	var rlDryRun bool
	ratelimitCmd := &cobra.Command{
		Use:     "ratelimit [id]",
		Short:   "Set TCP throughput cap in KiB/s for a proxy rule (0 = unlimited)",
		Example: "  anywherectl proxy ratelimit 12 --kbps 1024\n  anywherectl proxy ratelimit --port 8080 --kbps 0",
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("kbps") || rlKBps < 0 {
				return errUsage("--kbps=<non-negative integer> is required (0 = unlimited)")
			}
			c, _, err := a.newClient()
			if err != nil {
				return err
			}
			id, err := resolveProxyID(cmd.Context(), c, args, rlPort)
			if err != nil {
				return err
			}
			if rlDryRun {
				return writeJSON(a.out, map[string]interface{}{"dry_run": true, "action": "proxy_ratelimit", "id": id, "bandwidth_limit_kbps": rlKBps})
			}
			updated, err := c.SetProxyBandwidthLimit(cmd.Context(), id, rlKBps)
			if err != nil {
				return err
			}
			if a.jsonMode() {
				return writeJSON(a.out, updated)
			}
			if updated.BandwidthLimitKBps <= 0 {
				_, err = fmt.Fprintf(a.out, "Proxy #%d rate limit cleared (unlimited)\n", updated.ID)
				return err
			}
			_, err = fmt.Fprintf(a.out, "Proxy #%d rate limit is now %d KiB/s\n", updated.ID, updated.BandwidthLimitKBps)
			return err
		},
	}
	ratelimitCmd.Flags().IntVarP(&rlPort, "port", "p", 0, "Resolve proxy ID by remote port")
	ratelimitCmd.Flags().IntVar(&rlKBps, "kbps", 0, "TCP throughput limit in KiB/s (0 = unlimited)")
	ratelimitCmd.Flags().BoolVar(&rlDryRun, "dry-run", false, "Preview change without applying")

	cmd.AddCommand(listCmd, addCmd, updateCmd, toggleCmd, remarkCmd, p2pCmd, compressCmd, ratelimitCmd, a.proxyListenIPCmd(), a.proxyProbeCmd(), a.proxyAllowTempCmd(), a.proxyCheckPortCmd(), a.proxyExportCmd(), a.proxyImportCmd(), deleteCmd)
	return cmd
}

func resolveProxyID(ctx context.Context, c *client.Client, args []string, port int) (int64, error) {
	if len(args) > 0 {
		id, err := strconv.ParseInt(args[0], 10, 64)
		if err != nil || id <= 0 {
			return 0, errUsage("invalid proxy id %q", args[0])
		}
		return id, nil
	}
	if port <= 0 {
		return 0, errUsage("provide proxy <id> or --port")
	}
	proxies, err := c.ListProxies(ctx)
	if err != nil {
		return 0, err
	}
	var matches []client.ProxyConfig
	for _, p := range proxies {
		if int(p.RemotePort) == port {
			matches = append(matches, p)
		}
	}
	if len(matches) == 0 {
		return 0, &client.APIError{StatusCode: 404, Message: fmt.Sprintf("no proxy found for port %d", port)}
	}
	if len(matches) > 1 {
		return 0, errUsage("multiple proxies match port %d; specify proxy ID explicitly", port)
	}
	return matches[0].ID, nil
}

// ---- conn ----

func (a *cliApp) connCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "conn", Short: "Inspect and manage active tunnel connections"}

	var userFilter, zoneFilter string
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List active proxied connections",
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, _, err := a.newClient()
			if err != nil {
				return err
			}
			conns, err := c.ListConns(cmd.Context(), userFilter, zoneFilter)
			if err != nil {
				return err
			}
			if a.jsonMode() {
				return writeJSON(a.out, conns)
			}
			rows := make([][]string, 0, len(conns))
			for _, cn := range conns {
				rows = append(rows, []string{
					strconv.FormatInt(cn.ID, 10),
					cn.SrcRemoteAddr,
					cn.SrcLocalAddr,
					cn.DstName,
					cn.SrcName,
				})
			}
			return writeTable(a.out, []string{"ID", "CLIENT", "ENTRY", "AGENT", "TARGET"}, rows)
		},
	}
	listCmd.Flags().StringVarP(&userFilter, "user", "u", "", "Filter by username")
	listCmd.Flags().StringVarP(&zoneFilter, "zone", "z", "", "Filter by zone name")

	var killDryRun bool
	killCmd := &cobra.Command{
		Use:   "kill <id>",
		Short: "Terminate an active connection by ID",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := strconv.ParseInt(args[0], 10, 64)
			if err != nil || id <= 0 {
				return errUsage("invalid connection id %q", args[0])
			}
			if killDryRun {
				return writeJSON(a.out, map[string]interface{}{"dry_run": true, "action": "conn_kill", "id": id})
			}
			c, _, err := a.newClient()
			if err != nil {
				return err
			}
			if err := c.KillConn(cmd.Context(), id); err != nil {
				return err
			}
			if a.jsonMode() {
				return writeJSON(a.out, map[string]interface{}{"status": "killed", "id": id})
			}
			_, err = fmt.Fprintf(a.out, "Killed connection #%d\n", id)
			return err
		},
	}
	killCmd.Flags().BoolVar(&killDryRun, "dry-run", false, "Preview termination without applying")

	cmd.AddCommand(listCmd, killCmd)
	return cmd
}

// ---- whitelist ----

func (a *cliApp) whitelistCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "whitelist", Short: "Inspect whitelist deny logs"}
	var limit int
	denysCmd := &cobra.Command{
		Use:   "denys",
		Short: "List recent client IPs rejected by proxy whitelists",
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, _, err := a.newClient()
			if err != nil {
				return err
			}
			denys, err := c.ListWhitelistDenys(cmd.Context(), limit)
			if err != nil {
				return err
			}
			if a.jsonMode() {
				return writeJSON(a.out, denys)
			}
			rows := make([][]string, 0, len(denys))
			for _, d := range denys {
				rows = append(rows, []string{
					strconv.FormatInt(d.ID, 10),
					d.UserName + "/" + d.ZoneName,
					d.LocalAddr,
					d.IP,
					time.Unix(d.Ctime, 0).Format(time.RFC3339),
				})
			}
			return writeTable(a.out, []string{"ID", "OWNER/ZONE", "TARGET", "BLOCKED_IP", "TIME"}, rows)
		},
	}
	denysCmd.Flags().IntVar(&limit, "limit", 20, "Maximum number of deny records to return")
	cmd.AddCommand(denysCmd)
	return cmd
}

// ---- diagnose ----

type diagnoseReport struct {
	Port        int                    `json:"port"`
	Healthy     bool                   `json:"healthy"`
	Issues      []string               `json:"issues"`
	Proxies     []client.ProxyConfig   `json:"proxies"`
	ZoneAgents  []agentView            `json:"zone_agents"`
	RecentDenys []client.WhitelistDeny `json:"recent_denys"`
	Probes      []client.ProbeResult   `json:"probes,omitempty"`
}

func (a *cliApp) diagnoseCmd() *cobra.Command {
	var port int
	cmd := &cobra.Command{
		Use:     "diagnose",
		Short:   "Run an end-to-end diagnostic check for a proxy port",
		Example: "  anywherectl diagnose --port 8080",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if port <= 0 || port > 65535 {
				return errUsage("--port must be between 1 and 65535")
			}
			c, _, err := a.newClient()
			if err != nil {
				return err
			}
			proxies, err := c.ListProxies(cmd.Context())
			if err != nil {
				return err
			}
			agents, err := c.ListAgents(cmd.Context())
			if err != nil {
				return err
			}
			denys, _ := c.ListWhitelistDenys(cmd.Context(), 50)

			report := diagnoseReport{
				Port:        port,
				Healthy:     true,
				Issues:      []string{},
				Proxies:     []client.ProxyConfig{},
				ZoneAgents:  []agentView{},
				RecentDenys: []client.WhitelistDeny{},
			}
			zonesSeen := map[string]bool{}
			targetsSeen := map[string]bool{}
			for _, p := range proxies {
				if int(p.RemotePort) == port {
					report.Proxies = append(report.Proxies, p)
					zonesSeen[p.UserName+"/"+p.ZoneName] = true
					targetsSeen[p.LocalAddr] = true
					if p.IsWhitelistOn && strings.TrimSpace(p.WhitelistIps) == "" {
						report.Healthy = false
						report.Issues = append(report.Issues, fmt.Sprintf("proxy #%d has whitelist enabled with empty CIDR list (blocks all traffic)", p.ID))
					}
				}
			}
			if len(report.Proxies) == 0 {
				report.Healthy = false
				report.Issues = append(report.Issues, fmt.Sprintf("no proxy config found listening on port %d", port))
			}

			now := time.Now()
			healthyByZone := map[string]int{}
			for _, ag := range agents {
				key := ag.UserName + "/" + ag.ZoneName
				if !zonesSeen[key] {
					continue
				}
				h := isAgentHealthy(ag, now)
				if h {
					healthyByZone[key]++
				}
				report.ZoneAgents = append(report.ZoneAgents, agentView{Agent: ag, Healthy: h})
			}
			for key := range zonesSeen {
				if healthyByZone[key] == 0 {
					report.Healthy = false
					report.Issues = append(report.Issues, fmt.Sprintf("zone %s has no healthy agents (heartbeat > %v or offline)", key, agentHealthyWindow))
				}
			}

			for _, p := range report.Proxies {
				if p.ListenType == "" || strings.EqualFold(p.ListenType, "tcp") {
					if pr, perr := c.ProbeProxy(cmd.Context(), p.ID); perr == nil && pr != nil {
						report.Probes = append(report.Probes, *pr)
						if !pr.Reachable {
							report.Healthy = false
							report.Issues = append(report.Issues, fmt.Sprintf("proxy #%d backend %s unreachable: %s", p.ID, pr.LocalAddr, pr.Error))
						}
					}
				}
			}

			for _, d := range denys {
				if targetsSeen[d.LocalAddr] {
					report.RecentDenys = append(report.RecentDenys, d)
				}
			}
			if len(report.RecentDenys) > 0 {
				report.Issues = append(report.Issues, fmt.Sprintf("%d recent whitelist deny record(s) matched this proxy target", len(report.RecentDenys)))
			}

			if a.jsonMode() {
				return writeJSON(a.out, report)
			}
			status := "HEALTHY"
			if !report.Healthy {
				status = "UNHEALTHY"
			}
			_, _ = fmt.Fprintf(a.out, "Port %d: %s\n", report.Port, status)
			if len(report.Issues) == 0 {
				_, _ = fmt.Fprintln(a.out, "No issues detected.")
			} else {
				for _, issue := range report.Issues {
					_, _ = fmt.Fprintf(a.out, "- %s\n", issue)
				}
			}
			return nil
		},
	}
	cmd.Flags().IntVarP(&port, "port", "p", 0, "Remote proxy port to diagnose (required)")
	return cmd
}
