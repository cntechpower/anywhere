package zone

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cntechpower/anywhere/conn"
	"github.com/cntechpower/anywhere/constants"
	"github.com/cntechpower/anywhere/dao/config"
	"github.com/cntechpower/anywhere/dao/connlist"
	"github.com/cntechpower/anywhere/dao/whitelist"
	"github.com/cntechpower/anywhere/internal/log"
	"github.com/cntechpower/anywhere/internal/metrics"
	"github.com/cntechpower/anywhere/model"
	"github.com/cntechpower/anywhere/server/api/auth"
	zoneagent "github.com/cntechpower/anywhere/server/zone/agent"
	"github.com/cntechpower/anywhere/util"
)

var errNoHealthyAgent = errors.New("no healthy agent available")

type IZone interface {
	IsAgentExists(agentId string) bool
	RegisterAgent(agentId string, c net.Conn) (isUpdate bool)
	RegisterAgentMux(agentId string, c net.Conn) error
	AddProxyConfig(config *model.ProxyConfig) error
	RemoveProxyConfig(remotePort int, localAddr string) error
	ListJoinedConnections() []*model.JoinedConnListItem
	KillJoinedConnById(id uint) error
	FlushJoinedConnections()
	GetCurrentConnectionCount() int
	UpdateProxyConfigWhiteListConfig(remotePort int, localAddr, whiteCidrs string, whiteListEnable bool) error
	SetProxyConfigEnabled(remotePort int, localAddr string, enabled bool) error
	SetProxyConfigRemark(remotePort int, localAddr, remark string) error
	SetProxyConfigPreferP2P(remotePort int, localAddr string, preferP2P bool) error
	SetProxyConfigCompress(remotePort int, localAddr string, compress bool) error
	SetProxyConfigBandwidthLimit(remotePort int, localAddr string, kbps int) error
	SetProxyConfigListenIP(remotePort int, localAddr, listenIP string) error
	ProbeProxy(ctx context.Context, remotePort int, localAddr string) (reachable bool, latencyMs int64, agentID string, err error)
	OpenTCPConn(remotePort int, localAddr string) (net.Conn, error)

	Infos() []*model.AgentInfoInServer
	Info() *model.ZoneInfo
	GetProxyConfigCount() int
	ListProxyConfigs() []*model.ProxyConfig

	PutProxyConnection(ctx context.Context, fromAgentId, localAddr, token string, c net.Conn) error
	HandleUDPResponse(msg *model.UDPDataMsg)
	RequestP2PPunch(ctx context.Context, remotePort int, localAddr, clientIP string, msg *model.P2PPunchReqMsg) error

	FlushStats()
	CleanupAgents(timeout time.Duration)
	Shutdown()
}

type Zone struct {
	zoneName string
	userName string

	agentsRwMutex sync.RWMutex
	agents        map[string]zoneagent.IAgent

	proxyConfigMutex sync.RWMutex
	proxyConfigs     map[string]*ProxyConfigStats

	connectionPool conn.ConnectionPool
	joinedConns    *connlist.JoinedConnList
	idleTimeout    time.Duration

	// udpSessionRoutes maps sessionID (uint32) -> *udpProxy for lock-free O(1)
	// response routing on the UDP hot path.
	udpSessionRoutes sync.Map

	closeCh   chan struct{}
	closeOnce sync.Once
	wg        sync.WaitGroup
}

func NewZone(userName, zoneName string, idleTimeout time.Duration) IZone {
	z := &Zone{
		userName:     userName,
		zoneName:     zoneName,
		agents:       make(map[string]zoneagent.IAgent),
		proxyConfigs: make(map[string]*ProxyConfigStats),
		closeCh:      make(chan struct{}),
		joinedConns:  connlist.NewJoinedConnList(userName, zoneName),
		idleTimeout:  idleTimeout,
	}
	z.connectionPool = conn.NewConnectionPoolForZone(zoneName, z.requestNewProxyConn)
	if err := z.restoreProxyConfig(); err != nil {
		log.Errorf(log.NewHeader("restoreProxyConfig"), "restore proxy config for %s/%s: %v", userName, zoneName, err)
	}
	return z
}

func (z *Zone) RegisterAgent(agentId string, c net.Conn) (isUpdate bool) {
	h := log.NewHeader("zone").With("user", z.userName, "zone", z.zoneName, "agent_id", agentId)
	z.agentsRwMutex.Lock()
	defer z.agentsRwMutex.Unlock()
	if a, ok := z.agents[agentId]; ok {
		h.Info("reset admin conn")
		a.ResetAdminConn(c)
		return true
	}
	h.Info("build admin conn")
	z.agents[agentId] = zoneagent.NewAgentInfo(z.userName, z.zoneName, agentId, c, z.HandleUDPResponse)
	return false
}

func (z *Zone) RegisterAgentMux(agentId string, c net.Conn) error {
	z.agentsRwMutex.RLock()
	a, ok := z.agents[agentId]
	z.agentsRwMutex.RUnlock()
	if !ok {
		return fmt.Errorf("agent %s is not registered in zone %s", agentId, z.zoneName)
	}
	return a.AddMuxSession(c)
}

func (z *Zone) IsAgentExists(agentId string) bool {
	z.agentsRwMutex.RLock()
	defer z.agentsRwMutex.RUnlock()
	_, ok := z.agents[agentId]
	return ok
}

func (z *Zone) GetCurrentConnectionCount() int {
	return z.joinedConns.Count()
}

func (z *Zone) getProxyConfigMapKey(remotePort int, localAddr string) string {
	return fmt.Sprintf("%d:%s", remotePort, localAddr)
}

// AddProxyConfig binds the listener synchronously so the caller learns about
// port conflicts instead of receiving a success response for a dead config.
func (z *Zone) AddProxyConfig(cfg *model.ProxyConfig) error {
	key := z.getProxyConfigMapKey(cfg.RemotePort, cfg.LocalAddr)
	z.proxyConfigMutex.Lock()
	defer z.proxyConfigMutex.Unlock()
	if _, exist := z.proxyConfigs[key]; exist {
		return fmt.Errorf("proxy config %s already exists in zone %s", key, z.zoneName)
	}

	acl, err := auth.NewWhiteListValidator(cfg.RemotePort, cfg.ZoneName, cfg.LocalAddr, cfg.WhiteCidrList, cfg.IsWhiteListOn)
	if err != nil {
		return fmt.Errorf("init whitelist: %w", err)
	}
	p := newProxyConfigStats(cfg, acl)
	if !cfg.IsEnabled() {
		z.proxyConfigs[key] = p
		log.NewHeader("zone").Info("loaded disabled proxy",
			"user", cfg.UserName, "zone", z.zoneName, "protocol", cfg.ListenType,
			"port", cfg.RemotePort, "local_addr", cfg.LocalAddr)
		return nil
	}
	if err := z.startProxyListener(p); err != nil {
		return err
	}
	z.proxyConfigs[key] = p
	return nil
}

func (z *Zone) startProxyListener(p *ProxyConfigStats) error {
	closeCh := p.resetCloseChan()
	listenIP := p.EffectiveListenIP()
	if net.ParseIP(listenIP) == nil {
		return fmt.Errorf("%w: invalid listen_ip %q", model.ErrInvalidArgument, listenIP)
	}
	addr := net.JoinHostPort(listenIP, strconv.Itoa(p.RemotePort))
	if p.ListenType == model.ListenTypeUDP {
		ln, err := util.ListenUdp(addr)
		if err != nil {
			return fmt.Errorf("listen udp on port %d: %w", p.RemotePort, err)
		}
		var up *udpProxy
		up = newUDPProxy(p, ln,
			func(preferredAgentID string, sessionID uint32, data []byte) (string, error) {
				a := z.chooseAgentPrefer(preferredAgentID)
				if a == nil {
					return "", errNoHealthyAgent
				}
				return a.Info().Id, a.SendUDPData(sessionID, p.LocalAddr, data)
			},
			func(sessionID uint32) {
				z.udpSessionRoutes.Store(sessionID, up)
			},
			func(sessionID uint32) {
				z.udpSessionRoutes.Delete(sessionID)
			},
		)
		p.closeMu.Lock()
		p.udp = up
		p.closeMu.Unlock()
		metrics.ProxyConfigsActive.WithLabelValues(p.UserName, z.zoneName, model.ListenTypeUDP).Inc()
		z.wg.Add(1)
		go z.serveUDP(p, up, closeCh)
		log.NewHeader("zone").Info("added proxy listener",
			"user", p.UserName, "zone", z.zoneName, "protocol", model.ListenTypeUDP,
			"listen_ip", listenIP, "port", p.RemotePort, "local_addr", p.LocalAddr)
		return nil
	}

	ln, err := util.ListenTcp(addr)
	if err != nil {
		return fmt.Errorf("listen tcp on port %d: %w", p.RemotePort, err)
	}
	p.closeMu.Lock()
	p.tcpLn = ln
	p.closeMu.Unlock()
	metrics.ProxyConfigsActive.WithLabelValues(p.UserName, z.zoneName, model.ListenTypeTCP).Inc()
	z.wg.Add(1)
	go z.serveTCP(p, ln, closeCh)
	log.NewHeader("zone").Info("added proxy listener",
		"user", p.UserName, "zone", z.zoneName, "protocol", model.ListenTypeTCP,
		"listen_ip", listenIP, "port", p.RemotePort, "local_addr", p.LocalAddr)
	return nil
}

func (z *Zone) SetProxyConfigEnabled(remotePort int, localAddr string, enabled bool) error {
	key := z.getProxyConfigMapKey(remotePort, localAddr)
	z.proxyConfigMutex.Lock()
	p, ok := z.proxyConfigs[key]
	z.proxyConfigMutex.Unlock()
	if !ok {
		return fmt.Errorf("%w: no such proxy config %s in zone %s", model.ErrNotFound, localAddr, z.zoneName)
	}
	if !enabled {
		p.updateEnabled(false)
		if p.stopListener() {
			proto := model.ListenTypeTCP
			if p.ListenType == model.ListenTypeUDP {
				proto = model.ListenTypeUDP
			}
			metrics.ProxyConfigsActive.WithLabelValues(p.UserName, z.zoneName, proto).Dec()
		}
		return nil
	}
	if p.snapshot().IsEnabled() && !p.closed() {
		return nil
	}
	if err := z.startProxyListener(p); err != nil {
		return err
	}
	p.updateEnabled(true)
	return nil
}

func (z *Zone) SetProxyConfigRemark(remotePort int, localAddr, remark string) error {
	key := z.getProxyConfigMapKey(remotePort, localAddr)
	z.proxyConfigMutex.RLock()
	p, ok := z.proxyConfigs[key]
	z.proxyConfigMutex.RUnlock()
	if !ok {
		return fmt.Errorf("%w: no such proxy config %s in zone %s", model.ErrNotFound, localAddr, z.zoneName)
	}
	p.updateRemark(remark)
	return nil
}

func (z *Zone) SetProxyConfigPreferP2P(remotePort int, localAddr string, preferP2P bool) error {
	key := z.getProxyConfigMapKey(remotePort, localAddr)
	z.proxyConfigMutex.RLock()
	p, ok := z.proxyConfigs[key]
	z.proxyConfigMutex.RUnlock()
	if !ok {
		return fmt.Errorf("%w: no such proxy config %s in zone %s", model.ErrNotFound, localAddr, z.zoneName)
	}
	p.updatePreferP2P(preferP2P)
	return nil
}

func (z *Zone) SetProxyConfigCompress(remotePort int, localAddr string, compress bool) error {
	key := z.getProxyConfigMapKey(remotePort, localAddr)
	z.proxyConfigMutex.RLock()
	p, ok := z.proxyConfigs[key]
	z.proxyConfigMutex.RUnlock()
	if !ok {
		return fmt.Errorf("%w: no such proxy config %s in zone %s", model.ErrNotFound, localAddr, z.zoneName)
	}
	p.updateCompress(compress)
	return nil
}

func (z *Zone) SetProxyConfigBandwidthLimit(remotePort int, localAddr string, kbps int) error {
	key := z.getProxyConfigMapKey(remotePort, localAddr)
	z.proxyConfigMutex.RLock()
	p, ok := z.proxyConfigs[key]
	z.proxyConfigMutex.RUnlock()
	if !ok {
		return fmt.Errorf("%w: no such proxy config %s in zone %s", model.ErrNotFound, localAddr, z.zoneName)
	}
	p.updateBandwidthLimitKBps(kbps)
	return nil
}

func (z *Zone) SetProxyConfigListenIP(remotePort int, localAddr, listenIP string) error {
	listenIP = strings.TrimSpace(listenIP)
	if listenIP != "" && net.ParseIP(listenIP) == nil {
		return fmt.Errorf("%w: invalid listen_ip %q", model.ErrInvalidArgument, listenIP)
	}
	key := z.getProxyConfigMapKey(remotePort, localAddr)
	z.proxyConfigMutex.Lock()
	p, ok := z.proxyConfigs[key]
	z.proxyConfigMutex.Unlock()
	if !ok {
		return fmt.Errorf("%w: no such proxy config %s in zone %s", model.ErrNotFound, localAddr, z.zoneName)
	}
	snap := p.snapshot()
	if snap.ListenIP == listenIP {
		return nil
	}
	oldIP := snap.ListenIP
	p.updateListenIP(listenIP)
	if snap.IsEnabled() {
		proto := model.ListenTypeTCP
		if p.ListenType == model.ListenTypeUDP {
			proto = model.ListenTypeUDP
		}
		if p.stopListener() {
			metrics.ProxyConfigsActive.WithLabelValues(p.UserName, z.zoneName, proto).Dec()
		}
		if err := z.startProxyListener(p); err != nil {
			// Best-effort rollback to previous listen IP if rebind fails.
			p.updateListenIP(oldIP)
			_ = z.startProxyListener(p)
			return fmt.Errorf("rebind listener to %q: %w", listenIP, err)
		}
	}
	return nil
}

func (z *Zone) ProbeProxy(ctx context.Context, remotePort int, localAddr string) (bool, int64, string, error) {
	key := z.getProxyConfigMapKey(remotePort, localAddr)
	z.proxyConfigMutex.RLock()
	p, ok := z.proxyConfigs[key]
	z.proxyConfigMutex.RUnlock()
	if !ok {
		return false, 0, "", fmt.Errorf("%w: no such proxy config %s in zone %s", model.ErrNotFound, localAddr, z.zoneName)
	}
	start := time.Now()
	stream, agentID, err := z.openMuxTCPStream(p.LocalAddr, false)
	if err != nil {
		return false, time.Since(start).Milliseconds(), agentID, err
	}
	_ = stream.Close()
	return true, time.Since(start).Milliseconds(), agentID, nil
}

// OpenTCPConn opens a raw TCP stream through the zone's best healthy agent to localAddr.
func (z *Zone) OpenTCPConn(remotePort int, localAddr string) (net.Conn, error) {
	key := z.getProxyConfigMapKey(remotePort, localAddr)
	z.proxyConfigMutex.RLock()
	p, ok := z.proxyConfigs[key]
	z.proxyConfigMutex.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: no such proxy config %s in zone %s", model.ErrNotFound, localAddr, z.zoneName)
	}
	stream, _, err := z.openMuxTCPStream(p.LocalAddr, p.isCompress())
	if err != nil {
		return nil, err
	}
	return stream, nil
}

// RequestP2PPunch enforces the rule's IP whitelist against clientIP before
// sending the one-time punch signal to an online agent.
func (z *Zone) RequestP2PPunch(ctx context.Context, remotePort int, localAddr, clientIP string, msg *model.P2PPunchReqMsg) error {
	key := z.getProxyConfigMapKey(remotePort, localAddr)
	z.proxyConfigMutex.RLock()
	p, ok := z.proxyConfigs[key]
	z.proxyConfigMutex.RUnlock()
	if !ok {
		return fmt.Errorf("%w: no such proxy config %s in zone %s", model.ErrNotFound, localAddr, z.zoneName)
	}
	if !p.acl.IpInWhiteList(ctx, clientIP) {
		metrics.P2PPunchTotal.WithLabelValues(z.zoneName, "rejected_whitelist").Inc()
		return fmt.Errorf("%w: client ip %s rejected by whitelist", model.ErrForbidden, clientIP)
	}
	a := z.chooseAgent()
	if a == nil {
		metrics.P2PPunchTotal.WithLabelValues(z.zoneName, "rejected_no_agent").Inc()
		return fmt.Errorf("%w: %v", model.ErrConflict, errNoHealthyAgent)
	}
	if err := a.SendP2PPunchReq(msg); err != nil {
		metrics.P2PPunchTotal.WithLabelValues(z.zoneName, "error").Inc()
		return err
	}
	metrics.P2PPunchTotal.WithLabelValues(z.zoneName, "requested").Inc()
	return nil
}

func (z *Zone) RemoveProxyConfig(remotePort int, localAddr string) error {
	key := z.getProxyConfigMapKey(remotePort, localAddr)
	z.proxyConfigMutex.Lock()
	p, ok := z.proxyConfigs[key]
	if ok {
		delete(z.proxyConfigs, key)
	}
	z.proxyConfigMutex.Unlock()
	if !ok {
		return fmt.Errorf("no such proxy config %s", key)
	}
	proto := model.ListenTypeTCP
	if p.ListenType == model.ListenTypeUDP {
		proto = model.ListenTypeUDP
	}
	if p.stopListener() {
		metrics.ProxyConfigsActive.WithLabelValues(p.UserName, z.zoneName, proto).Dec()
	}
	return nil
}

func (z *Zone) Infos() []*model.AgentInfoInServer {
	proxyCount := z.GetProxyConfigCount()
	z.agentsRwMutex.RLock()
	defer z.agentsRwMutex.RUnlock()
	res := make([]*model.AgentInfoInServer, 0, len(z.agents))
	for _, a := range z.agents {
		info := a.Info()
		info.ProxyConfigCount = proxyCount
		res = append(res, info)
	}
	return res
}

func (z *Zone) Info() *model.ZoneInfo {
	z.agentsRwMutex.RLock()
	count := len(z.agents)
	z.agentsRwMutex.RUnlock()
	return &model.ZoneInfo{
		UserName:    z.userName,
		ZoneName:    z.zoneName,
		AgentsCount: int64(count),
	}
}

func (z *Zone) GetProxyConfigCount() int {
	z.proxyConfigMutex.RLock()
	defer z.proxyConfigMutex.RUnlock()
	return len(z.proxyConfigs)
}

func (z *Zone) ListProxyConfigs() []*model.ProxyConfig {
	z.proxyConfigMutex.RLock()
	defer z.proxyConfigMutex.RUnlock()
	if len(z.proxyConfigs) == 0 {
		return nil
	}
	res := make([]*model.ProxyConfig, 0, len(z.proxyConfigs))
	for _, c := range z.proxyConfigs {
		res = append(res, c.snapshot())
	}
	return res
}

func (z *Zone) UpdateProxyConfigWhiteListConfig(remotePort int, localAddr, whiteCidrs string, whiteListEnable bool) error {
	key := z.getProxyConfigMapKey(remotePort, localAddr)
	z.proxyConfigMutex.RLock()
	c, ok := z.proxyConfigs[key]
	z.proxyConfigMutex.RUnlock()
	if !ok {
		return fmt.Errorf("no such proxy config %s in zone %s", localAddr, z.zoneName)
	}
	// Validate and parse CIDRs before toggling enable so an invalid input
	// never leaves the ACL in a half-updated state.
	if err := c.acl.UpdateCidrs(whiteCidrs); err != nil {
		return err
	}
	c.acl.SetEnable(whiteListEnable)
	c.updateWhiteList(whiteListEnable, whiteCidrs)
	return nil
}

// ---- TCP ----

func (z *Zone) serveTCP(p *ProxyConfigStats, ln *net.TCPListener, closeCh <-chan struct{}) {
	defer z.wg.Done()
	h := log.NewHeader("tunnel").With("user", p.UserName, "zone", p.ZoneName, "protocol", "tcp", "port", p.RemotePort, "local_addr", p.LocalAddr)
	h.Info("starting tcp listener")

	sem := make(chan struct{}, constants.ProxyMaxConnectionsPerConfig)
	for {
		c, err := ln.AcceptTCP()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				h.Infof("listener closed")
				return
			}
			select {
			case <-z.closeCh:
				return
			case <-closeCh:
				return
			case <-time.After(50 * time.Millisecond):
			}
			h.Errorf("accept new conn error: %v", err)
			continue
		}
		select {
		case <-z.closeCh:
			_ = c.Close()
			return
		case <-closeCh:
			_ = c.Close()
			return
		default:
		}
		select {
		case sem <- struct{}{}:
		default:
			p.AddConnectRejectedCount(1)
			metrics.TunnelConnectionsTotal.WithLabelValues(p.UserName, p.ZoneName, strconv.Itoa(p.RemotePort), "tcp", "rejected_limit").Inc()
			_ = c.Close()
			continue
		}
		go func(c *net.TCPConn) {
			defer func() { <-sem }()
			z.handleTCPProxyConnection(c, p)
		}(c)
	}
}

func (z *Zone) handleTCPProxyConnection(c net.Conn, p *ProxyConfigStats) {
	ctx := context.Background()
	ip, _, err := net.SplitHostPort(c.RemoteAddr().String())
	if err != nil {
		_ = c.Close()
		return
	}
	portStr := strconv.Itoa(p.RemotePort)

	if !p.acl.IpInWhiteList(ctx, ip) {
		_ = c.Close()
		p.AddConnectRejectedCount(1)
		metrics.WhitelistDenysTotal.WithLabelValues(p.UserName, p.ZoneName, portStr, "tcp").Inc()
		metrics.TunnelConnectionsTotal.WithLabelValues(p.UserName, p.ZoneName, portStr, "tcp", "rejected_whitelist").Inc()
		if p.shouldRecordDeny(ip) {
			_ = whitelist.AddWhiteListDenyIp(p.RemotePort, p.UserName, p.ZoneName, p.LocalAddr, ip)
			log.NewHeader("whitelist").Warn("connection rejected by whitelist",
				"user", p.UserName, "zone", p.ZoneName, "protocol", "tcp",
				"port", p.RemotePort, "local_addr", p.LocalAddr, "client_ip", ip)
		}
		return
	}

	setupStart := time.Now()
	var dst *conn.WrappedConn
	if stream, agentID, muxErr := z.openMuxTCPStream(p.LocalAddr, p.isCompress()); muxErr == nil {
		dst = conn.NewWrappedConn(agentID, stream)
		metrics.TunnelSetupDuration.WithLabelValues(p.ZoneName, "mux").Observe(time.Since(setupStart).Seconds())
	} else {
		dst, err = z.connectionPool.Get(ctx, p.LocalAddr)
		if err != nil {
			_ = c.Close()
			p.AddConnectRejectedCount(1)
			metrics.TunnelConnectionsTotal.WithLabelValues(p.UserName, p.ZoneName, portStr, "tcp", "failed_backend").Inc()
			log.NewHeader("proxy").Warn("get backend conn failed",
				"user", p.UserName, "zone", p.ZoneName, "port", p.RemotePort,
				"local_addr", p.LocalAddr, "client_ip", ip, "error", err)
			return
		}
		if dst.GetConn() == nil {
			_ = c.Close()
			p.AddConnectRejectedCount(1)
			metrics.TunnelConnectionsTotal.WithLabelValues(p.UserName, p.ZoneName, portStr, "tcp", "failed_backend").Inc()
			return
		}
		metrics.TunnelSetupDuration.WithLabelValues(p.ZoneName, "pool").Observe(time.Since(setupStart).Seconds())
	}

	metrics.TunnelConnectionsTotal.WithLabelValues(p.UserName, p.ZoneName, portStr, "tcp", "accepted").Inc()
	metrics.TunnelActiveConnections.WithLabelValues(p.UserName, p.ZoneName, portStr, "tcp").Inc()
	defer metrics.TunnelActiveConnections.WithLabelValues(p.UserName, p.ZoneName, portStr, "tcp").Dec()

	idx := z.joinedConns.Add(ctx, conn.NewWrappedConn(p.LocalAddr, c), dst)
	bytesIn := metrics.TunnelBytesTotal.WithLabelValues(p.UserName, p.ZoneName, portStr, "tcp", "in")
	bytesOut := metrics.TunnelBytesTotal.WithLabelValues(p.UserName, p.ZoneName, portStr, "tcp", "out")
	kbps := p.bandwidthLimitKBps()
	remoteBridge := conn.WrapRateLimitedConn(dst.GetConn(), kbps)
	localBridge := conn.WrapRateLimitedConn(c, kbps)
	conn.JoinConnWithOptions(remoteBridge, localBridge, z.idleTimeout, func(localToRemoteDelta, remoteToLocalDelta uint64) {
		p.AddNetworkFlow(remoteToLocalDelta, localToRemoteDelta)
		if remoteToLocalDelta > 0 {
			bytesIn.Add(float64(remoteToLocalDelta))
		}
		if localToRemoteDelta > 0 {
			bytesOut.Add(float64(localToRemoteDelta))
		}
	})
	p.AddConnectCount(1)
	if err := z.joinedConns.Remove(idx); err != nil {
		log.Infof(log.NewHeader("proxy"), "remove joined conn %d: %v", idx, err)
	}
}

func (z *Zone) openMuxTCPStream(localAddr string, compress bool) (net.Conn, string, error) {
	a := z.chooseAgent()
	if a == nil {
		return nil, "", errNoHealthyAgent
	}
	stream, err := a.OpenTCPStreamWithOptions(localAddr, compress)
	if err != nil {
		return nil, "", err
	}
	return stream, a.Info().Id, nil
}

// ---- UDP ----

func (z *Zone) serveUDP(p *ProxyConfigStats, up *udpProxy, closeCh <-chan struct{}) {
	defer z.wg.Done()
	h := log.NewHeader(fmt.Sprintf("udp-tunnel-%s-(%d->%s)", p.UserName, p.RemotePort, p.LocalAddr))
	h.Infof("starting new udp listener on port %d", p.RemotePort)

	buf := make([]byte, constants.UDPMaxDatagramSize)
	for {
		n, client, err := up.listener.ReadFromUDP(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			select {
			case <-z.closeCh:
				return
			case <-closeCh:
				return
			case <-time.After(50 * time.Millisecond):
			}
			h.Errorf("read udp error: %v", err)
			continue
		}
		if !p.acl.IPInWhiteList(client.IP) {
			ip := client.IP.String()
			p.AddConnectRejectedCount(1)
			metrics.WhitelistDenysTotal.WithLabelValues(p.UserName, p.ZoneName, strconv.Itoa(p.RemotePort), "udp").Inc()
			metrics.TunnelConnectionsTotal.WithLabelValues(p.UserName, p.ZoneName, strconv.Itoa(p.RemotePort), "udp", "rejected_whitelist").Inc()
			if p.shouldRecordDeny(ip) {
				_ = whitelist.AddWhiteListDenyIp(p.RemotePort, p.UserName, p.ZoneName, p.LocalAddr, ip)
			}
			continue
		}
		up.handleDatagram(buf[:n], client)
	}
}

func (z *Zone) HandleUDPResponse(msg *model.UDPDataMsg) {
	if msg == nil {
		return
	}
	if v, ok := z.udpSessionRoutes.Load(msg.SessionID); ok {
		v.(*udpProxy).handleResponse(msg)
		return
	}
	z.proxyConfigMutex.RLock()
	var target *ProxyConfigStats
	for _, p := range z.proxyConfigs {
		if p.udp != nil && p.LocalAddr == msg.LocalAddr {
			target = p
			break
		}
	}
	z.proxyConfigMutex.RUnlock()
	if target == nil || target.udp == nil {
		return
	}
	target.udp.handleResponse(msg)
}

// ---- agent selection ----

func (z *Zone) chooseAgent() zoneagent.IAgent {
	return z.chooseAgentPrefer("")
}

func (z *Zone) chooseAgentPrefer(preferredID string) zoneagent.IAgent {
	z.agentsRwMutex.RLock()
	defer z.agentsRwMutex.RUnlock()
	if len(z.agents) == 0 {
		return nil
	}
	if preferredID != "" {
		if a, ok := z.agents[preferredID]; ok && a.IsHealthy() {
			return a
		}
	}
	healthy := make([]zoneagent.IAgent, 0, len(z.agents))
	for _, a := range z.agents {
		if a.IsHealthy() {
			healthy = append(healthy, a)
		}
	}
	if len(healthy) == 0 {
		return nil
	}
	if len(healthy) == 1 {
		return healthy[0]
	}
	// Prefer the healthy agent with the lowest positive heartbeat RTT; fall
	// back to random selection when no RTT samples have arrived yet.
	var best zoneagent.IAgent
	var bestRTT time.Duration
	for _, a := range healthy {
		rtt := a.LastRTT()
		if rtt <= 0 {
			continue
		}
		if best == nil || rtt < bestRTT {
			best = a
			bestRTT = rtt
		}
	}
	if best != nil {
		return best
	}
	//nolint:gosec // load balancing does not need a cryptographic RNG
	return healthy[rand.Intn(len(healthy))]
}

func (z *Zone) requestNewProxyConn(localAddr string) {
	a := z.chooseAgent()
	if a == nil {
		return
	}
	if err := a.AskProxyConn(localAddr); err != nil {
		log.Errorf(log.NewHeader("requestNewProxyConn"), "agent %s request new proxy conn for %s error: %v", a.Info().Id, localAddr, err)
	}
}

func (z *Zone) PutProxyConnection(ctx context.Context, fromAgentId, localAddr, token string, c net.Conn) error {
	z.agentsRwMutex.RLock()
	a, ok := z.agents[fromAgentId]
	z.agentsRwMutex.RUnlock()
	if !ok {
		return fmt.Errorf("agent %s is not registered in zone %s", fromAgentId, z.zoneName)
	}
	if !a.ConsumeProxyToken(localAddr, token) {
		return fmt.Errorf("invalid or expired proxy token for agent %s", fromAgentId)
	}
	return z.connectionPool.Put(ctx, localAddr, conn.NewWrappedConn(fromAgentId, c))
}

// ---- joined conns ----

func (z *Zone) ListJoinedConnections() []*model.JoinedConnListItem {
	items := z.joinedConns.List()
	z.proxyConfigMutex.RLock()
	for _, p := range z.proxyConfigs {
		if p.udp != nil {
			items = append(items, p.udp.snapshotSessions()...)
		}
	}
	z.proxyConfigMutex.RUnlock()
	return items
}

func (z *Zone) KillJoinedConnById(id uint) error {
	return z.joinedConns.KillById(id)
}

func (z *Zone) FlushJoinedConnections() {
	z.joinedConns.Flush()
}

// ---- lifecycle ----

func (z *Zone) restoreProxyConfig() error {
	header := log.NewHeader(fmt.Sprintf("restoreProxyConfig_%s_%s", z.userName, z.zoneName))
	return config.IteratorByZone(z.userName, z.zoneName, func(c *model.ProxyConfig) {
		if err := z.AddProxyConfig(c); err != nil {
			header.Errorf("restore config %+v error: %v", c, err)
		}
	})
}

// FlushStats persists dirty counters. Called periodically by the server.
func (z *Zone) FlushStats() {
	z.proxyConfigMutex.RLock()
	configs := make([]*ProxyConfigStats, 0, len(z.proxyConfigs))
	for _, p := range z.proxyConfigs {
		configs = append(configs, p)
	}
	z.proxyConfigMutex.RUnlock()
	for _, p := range configs {
		p.flush()
	}
}

// CleanupAgents removes agents that stopped sending heartbeats.
func (z *Zone) CleanupAgents(timeout time.Duration) {
	h := log.NewHeader("CleanupAgents")
	z.agentsRwMutex.Lock()
	var dead []zoneagent.IAgent
	for id, a := range z.agents {
		if a.LastAckRcvTime().Add(timeout).Before(time.Now()) {
			h.Infof("agent %s in zone %s missed heartbeats for %v, removing it", id, z.zoneName, timeout)
			delete(z.agents, id)
			dead = append(dead, a)
		}
	}
	z.agentsRwMutex.Unlock()
	for _, a := range dead {
		a.Close()
	}
}

func (z *Zone) Shutdown() {
	z.closeOnce.Do(func() {
		close(z.closeCh)
		z.proxyConfigMutex.Lock()
		configs := make([]*ProxyConfigStats, 0, len(z.proxyConfigs))
		for key, p := range z.proxyConfigs {
			configs = append(configs, p)
			delete(z.proxyConfigs, key)
		}
		z.proxyConfigMutex.Unlock()
		for _, p := range configs {
			proto := model.ListenTypeTCP
			if p.ListenType == model.ListenTypeUDP {
				proto = model.ListenTypeUDP
			}
			if p.stopListener() {
				metrics.ProxyConfigsActive.WithLabelValues(p.UserName, z.zoneName, proto).Dec()
			}
			p.flush()
		}

		z.agentsRwMutex.Lock()
		agents := make([]zoneagent.IAgent, 0, len(z.agents))
		for id, a := range z.agents {
			agents = append(agents, a)
			delete(z.agents, id)
		}
		z.agentsRwMutex.Unlock()
		for _, a := range agents {
			a.Close()
		}

		z.connectionPool.Close()
		z.joinedConns.Flush()
	})
	z.wg.Wait()
}
