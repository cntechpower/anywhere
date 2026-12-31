package client

// WhoAmI describes the currently authenticated caller.
type WhoAmI struct {
	UserName string `json:"user_name"`
	IsAdmin  bool   `json:"is_admin"`
	ReadOnly bool   `json:"read_only"`
	AuthType string `json:"auth_type"`
}

// Zone represents a user/zone group reported by /api/v1/zone/list.
type Zone struct {
	UserName   string `json:"user_name"`
	ZoneName   string `json:"zone_name"`
	AgentCount int64  `json:"agent_count"`
}

// Agent represents a connected agent reported by /api/v1/agent/list.
type Agent struct {
	UserName         string `json:"userName"`
	ZoneName         string `json:"zoneName"`
	AgentID          string `json:"agentId"`
	AgentAdminAddr   string `json:"agentAdminAddr"`
	LastAckSend      string `json:"lastAckSend"`
	LastAckRcv       string `json:"lastAckRcv"`
	ProxyConfigCount int64  `json:"proxyConfigCount"`
	LastRTTMs        int64  `json:"lastRttMs,omitempty"`
	MuxSessions      int    `json:"muxSessions,omitempty"`
}

// ProxyConfig represents a TCP/UDP proxy rule.
type ProxyConfig struct {
	ID                              int64  `json:"id"`
	UserName                        string `json:"user_name"`
	ZoneName                        string `json:"zone_name"`
	RemotePort                      int64  `json:"remote_port"`
	LocalAddr                       string `json:"local_addr"`
	IsWhitelistOn                   bool   `json:"is_whitelist_on"`
	WhitelistIps                    string `json:"whitelist_ips"`
	ListenType                      string `json:"listen_type"`
	ListenIP                        string `json:"listen_ip,omitempty"`
	NetworkFlowLocalToRemoteInBytes int64  `json:"network_flow_local_to_remote_in_bytes"`
	NetworkFlowRemoteToLocalInBytes int64  `json:"network_flow_remote_to_local_in_bytes"`
	ProxyConnectCount               int64  `json:"proxy_connect_count"`
	ProxyConnectRejectCount         int64  `json:"proxy_connect_reject_count"`
	Remark                          string `json:"remark,omitempty"`
	Enabled                         *bool  `json:"enabled,omitempty"`
	PreferP2P                       *bool  `json:"prefer_p2p,omitempty"`
	Compress                        *bool  `json:"compress,omitempty"`
	BandwidthLimitKBps              int    `json:"bandwidth_limit_kbps,omitempty"`
}

// IsEnabled reports whether the proxy rule is enabled (defaults to true when omitted by older servers).
func (p ProxyConfig) IsEnabled() bool {
	return p.Enabled == nil || *p.Enabled
}

// IsPreferP2P reports whether this proxy rule prefers P2P hole punching (defaults to false).
func (p ProxyConfig) IsPreferP2P() bool {
	return p.PreferP2P != nil && *p.PreferP2P
}

// IsCompress reports whether Snappy stream compression is enabled (defaults to false).
func (p ProxyConfig) IsCompress() bool {
	return p.Compress != nil && *p.Compress
}

// AddProxyRequest holds parameters for POST /api/v1/proxy/add.
type AddProxyRequest struct {
	UserName        string
	ZoneName        string
	RemotePort      int
	LocalAddr       string
	WhiteListEnable bool
	WhiteListIPs    string
	ListenType      string
	ListenIP        string
	Remark          string
	PreferP2P          bool
	Compress           bool
	BandwidthLimitKBps int
}

// UpdateProxyRequest holds parameters for POST /api/v1/proxy/update.
type UpdateProxyRequest struct {
	UserName        string
	ZoneName        string
	RemotePort      int
	LocalAddr       string
	WhiteListEnable bool
	WhiteListIPs    string
	Remark          string
	PreferP2P          *bool
	Compress           *bool
	BandwidthLimitKBps *int
}

// Summary represents /api/v1/summary.
type Summary struct {
	AgentTotalCount              int64         `json:"agent_total_count"`
	ProxyConfigTotalCount        int64         `json:"proxy_config_total_count"`
	ProxyConnectTotalCount       int64         `json:"proxy_connect_total_count"`
	ProxyConnectRejectCount      int64         `json:"proxy_connect_reject_count"`
	CurrentProxyConnectionCount  int64         `json:"current_proxy_connection_count"`
	NetworkFlowTotalCountInBytes int64         `json:"network_flow_total_count_in_bytes"`
	ProxyNetworkFlowTop10        []ProxyConfig `json:"proxy_network_flow_top10"`
	ProxyConnectRejectCountTop10 []ProxyConfig `json:"proxy_connect_reject_count_top10"`
}

// ConnItem represents an active proxied connection.
type ConnItem struct {
	ID            int64  `json:"id"`
	SrcName       string `json:"src_name"`
	DstName       string `json:"dst_name"`
	SrcRemoteAddr string `json:"src_remote_addr"`
	SrcLocalAddr  string `json:"src_local_addr"`
	DstRemoteAddr string `json:"dst_remote_addr"`
	DstLocalAddr  string `json:"dst_local_addr"`
}

// WhitelistDeny represents a blocked IP record.
type WhitelistDeny struct {
	ID        int64  `json:"id"`
	UserName  string `json:"user_name"`
	ZoneName  string `json:"zone_name"`
	LocalAddr string `json:"local_addr"`
	IP        string `json:"ip"`
	Ctime     int64  `json:"ctime"`
}

// P2PDialResponse is returned by POST /api/v1/proxy/p2p/dial.
type P2PDialResponse struct {
	Token          string `json:"token"`
	SessionKey     string `json:"session_key"`
	RendezvousAddr string `json:"rendezvous_addr"`
	LocalAddr      string `json:"local_addr"`
	RemotePort     int    `json:"remote_port"`
}

// AuditLog represents one control-plane audit log record from GET /api/v1/audit/list.
type AuditLog struct {
	ID        uint   `json:"ID"`
	CreatedAt string `json:"CreatedAt"`
	UserName  string `json:"user_name"`
	AuthType  string `json:"auth_type"`
	Action    string `json:"action"`
	Target    string `json:"target"`
	Detail    string `json:"detail"`
	ClientIP  string `json:"client_ip"`
}

// ProbeResult is returned by POST /api/v1/proxy/probe.
type ProbeResult struct {
	ProxyID   int64  `json:"proxy_id"`
	LocalAddr string `json:"local_addr"`
	Reachable bool   `json:"reachable"`
	LatencyMs int64  `json:"latency_ms"`
	AgentID   string `json:"agent_id"`
	Error     string `json:"error,omitempty"`
}

// TempWhitelistResponse is returned by POST /api/v1/proxy/whitelist/temp.
type TempWhitelistResponse struct {
	Proxy     ProxyConfig `json:"proxy"`
	CIDR      string      `json:"cidr"`
	ExpiresAt string      `json:"expires_at"`
}

// PortCheckResult is returned by GET /api/v1/proxy/port/check.
type PortCheckResult struct {
	Available       bool   `json:"available"`
	Port            int    `json:"port"`
	Protocol        string `json:"protocol"`
	ListenIP        string `json:"listen_ip"`
	Reason          string `json:"reason,omitempty"`
	ConflictProxyID uint   `json:"conflict_proxy_id,omitempty"`
	ConflictPaused  bool   `json:"conflict_paused,omitempty"`
	SuggestedPort   int    `json:"suggested_port,omitempty"`
}
