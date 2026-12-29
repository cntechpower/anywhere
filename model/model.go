package model

import (
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/cntechpower/anywhere/util"
)

type AgentInfoInServer struct {
	Id               string
	ZoneName         string
	UserName         string
	RemoteAddr       string
	LastAckSend      time.Time
	LastAckRcv       time.Time
	ProxyConfigCount int
	LastRTTMs        int64
	MuxSessions      int
}

type ZoneInfo struct {
	UserName    string
	ZoneName    string
	AgentsCount int64
}

type AgentInfoInAgent struct {
	Id          string
	LocalAddr   string
	ServerAddr  string
	LastAckSend string
	LastAckRcv  string
	Status      string
	MuxSessions int64
}

type ProxyConfigs struct {
	ProxyConfigs map[string] /*user*/ []*ProxyConfig
}

const (
	ListenTypeTCP = "tcp"
	ListenTypeUDP = "udp"
)

type ProxyConfig struct {
	gorm.Model
	UserName                        string `json:"user_name"`
	ZoneName                        string `json:"zone_name"`
	RemotePort                      int    `json:"remote_port"`
	LocalAddr                       string `json:"local_addr"`
	IsWhiteListOn                   bool   `json:"is_white_list_enable"`
	WhiteCidrList                   string `json:"white_cidr_list"`
	NetworkFlowRemoteToLocalInBytes uint64 `json:"network_in_bytes"`
	NetworkFlowLocalToRemoteInBytes uint64 `json:"network_out_bytes"`
	ProxyConnectCount               uint64 `json:"proxy_connect_count"`
	ProxyConnectRejectCount         uint64 `json:"proxy_connect_reject_count"`
	// 监听类型: TCP/UDP
	ListenType string `json:"listen_type"`
	// Remark is an optional human-friendly description for this proxy rule.
	Remark string `json:"remark"`
	// Enabled controls whether the listener is active. Nil is treated as true
	// for backward compatibility with older configs/clients.
	Enabled *bool `json:"enabled" gorm:"default:true"`
	// PreferP2P controls whether callers/visitors should attempt UDP P2P hole
	// punching before falling back to the relay path. Defaults to false.
	PreferP2P *bool `json:"prefer_p2p" gorm:"default:false"`
	// Compress enables per-rule Snappy stream compression over yamux TCP streams.
	// Defaults to false (low-CPU passthrough).
	Compress *bool `json:"compress" gorm:"default:false"`
	// ListenIP optionally restricts the server-side listener bind IP (e.g.
	// "127.0.0.1" for SSH-only tunnels). Defaults to "0.0.0.0" when empty.
	ListenIP string `json:"listen_ip"`
	// BandwidthLimitKBps caps TCP tunnel throughput in KiB/s (0 = unlimited).
	BandwidthLimitKBps int `json:"bandwidth_limit_kbps"`
}

// EffectiveListenIP returns ListenIP if configured, otherwise "0.0.0.0".
func (c *ProxyConfig) EffectiveListenIP() string {
	if c == nil || c.ListenIP == "" {
		return "0.0.0.0"
	}
	return c.ListenIP
}

// IsEnabled reports whether the proxy rule is enabled (defaults to true when unset).
func (c *ProxyConfig) IsEnabled() bool {
	return c == nil || c.Enabled == nil || *c.Enabled
}

// IsPreferP2P reports whether this proxy rule prefers P2P hole punching (defaults to false).
func (c *ProxyConfig) IsPreferP2P() bool {
	return c != nil && c.PreferP2P != nil && *c.PreferP2P
}

// IsCompress reports whether Snappy stream compression is enabled (defaults to false).
func (c *ProxyConfig) IsCompress() bool {
	return c != nil && c.Compress != nil && *c.Compress
}

// BoolPtr returns a pointer to v.
func BoolPtr(v bool) *bool {
	return &v
}

type WhiteListDenyRecord struct {
	gorm.Model
	UserName   string `json:"user_name"`
	ZoneName   string `json:"zone_name"`
	RemotePort int    `json:"remote_port"`
	LocalAddr  string `json:"local_addr"`
	IP         string `json:"ip"`
}

// AuditLog records control-plane mutating operations for troubleshooting and accountability.
type AuditLog struct {
	gorm.Model
	UserName string `json:"user_name" gorm:"index"`
	AuthType string `json:"auth_type"`
	Action   string `json:"action" gorm:"index"`
	Target   string `json:"target"`
	Detail   string `json:"detail"`
	ClientIP string `json:"client_ip"`
}

// TempWhitelistEntry tracks an expiring CIDR entry added to a proxy rule's whitelist.
type TempWhitelistEntry struct {
	gorm.Model
	ProxyID   uint      `json:"proxy_id" gorm:"index"`
	CIDR      string    `json:"cidr"`
	ExpiresAt time.Time `json:"expires_at" gorm:"index"`
}

type ServerSummary struct {
	AgentTotalCount              uint64
	CurrentProxyConnectionCount  uint64
	NetworkFlowTotalCountInBytes uint64
	ProxyConfigTotalCount        uint64
	ProxyConnectRejectCountTop10 []*ProxyConfig
	ProxyConnectTotalCount       uint64
	ProxyConnectRejectCount      uint64
	ProxyNetworkFlowTop10        []*ProxyConfig
	RefreshTime                  time.Time
}

// JoinedConnListItem describes one proxied connection. It lives in memory only.
type JoinedConnListItem struct {
	ID            uint      `json:"id"`
	CreatedAt     time.Time `json:"created_at"`
	UserName      string    `json:"user_name"`
	ZoneName      string    `json:"zone_name"`
	SrcName       string    `json:"src_name"`
	DstName       string    `json:"dst_name"`
	SrcRemoteAddr string    `json:"src_remote_addr"`
	SrcLocalAddr  string    `json:"src_local_addr"`
	DstRemoteAddr string    `json:"dst_remote_addr"`
	DstLocalAddr  string    `json:"dst_local_addr"`
}

type GroupConnList struct {
	UserName string
	ZoneName string
	List     []*JoinedConnListItem
}

func NewProxyConfig(userName, zoneName string, remotePort int, localAddr string, isWhiteListOn bool, whiteListIps, listenType string) (*ProxyConfig, error) {
	if err := util.CheckPortValid(remotePort); err != nil {
		return nil, fmt.Errorf("invalid remoteAddr %+v in config, error: %+v", localAddr, err)
	}
	if err := util.CheckAddrValid(localAddr); err != nil {
		return nil, fmt.Errorf("invalid localAddr %+v in config, error: %+v", localAddr, err)
	}
	return &ProxyConfig{
		UserName:      userName,
		ZoneName:      zoneName,
		RemotePort:    remotePort,
		LocalAddr:     localAddr,
		IsWhiteListOn: isWhiteListOn,
		WhiteCidrList: whiteListIps,
		ListenType:    listenType,
	}, nil
}

func GetPersistModels() []interface{} {
	res := make([]interface{}, 0)
	res = append(res,
		&ProxyConfig{},
		&WhiteListDenyRecord{},
		&AuditLog{},
		&TempWhitelistEntry{},
	)
	return res
}
