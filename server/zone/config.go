package zone

import (
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cntechpower/anywhere/dao/config"
	"github.com/cntechpower/anywhere/model"
	"github.com/cntechpower/anywhere/server/api/auth"
)

// ProxyConfigStats embeds the persisted proxy config and keeps the hot path
// counters in dedicated atomics. Counters are flushed to the database
// periodically by Zone.FlushStats instead of on every connection, which used to
// turn into a write storm under load.
//
// The embedded model is treated as immutable after construction (id included:
// the row is inserted before the config is published) except for the whitelist
// fields, which are guarded by cfgMu.
type ProxyConfigStats struct {
	*model.ProxyConfig

	cfgMu sync.RWMutex

	flowLocalToRemote atomic.Uint64
	flowRemoteToLocal atomic.Uint64
	connectCount      atomic.Uint64
	rejectCount       atomic.Uint64

	acl       *auth.WhiteListValidator
	closeChan chan struct{}
	closeMu   sync.Mutex
	dirty     atomic.Bool
	// tcpLn is the TCP listener of this config (nil for UDP or disabled configs).
	tcpLn *net.TCPListener
	// udp holds the sessions of a UDP proxy config; nil for TCP or disabled configs.
	udp *udpProxy

	denyMu sync.Mutex
	denyAt map[string]time.Time
}

func newProxyConfigStats(cfg *model.ProxyConfig, acl *auth.WhiteListValidator) *ProxyConfigStats {
	p := &ProxyConfigStats{
		ProxyConfig: cfg,
		acl:         acl,
		closeChan:   make(chan struct{}),
	}
	p.flowLocalToRemote.Store(cfg.NetworkFlowLocalToRemoteInBytes)
	p.flowRemoteToLocal.Store(cfg.NetworkFlowRemoteToLocalInBytes)
	p.connectCount.Store(cfg.ProxyConnectCount)
	p.rejectCount.Store(cfg.ProxyConnectRejectCount)
	return p
}

// Close stops the listener and the UDP session manager. Closing the listener
// is what unblocks the serving goroutine; only closing closeChan leaves
// Accept() blocked forever.
func (c *ProxyConfigStats) Close() {
	c.stopListener()
}

// stopListener shuts down any active TCP/UDP listener while keeping stats intact
// so a paused rule can be re-enabled later.
func (c *ProxyConfigStats) stopListener() (wasActive bool) {
	c.closeMu.Lock()
	ch := c.closeChan
	c.closeChan = nil
	tcpLn := c.tcpLn
	c.tcpLn = nil
	udpMgr := c.udp
	c.udp = nil
	c.closeMu.Unlock()

	if ch != nil {
		close(ch)
	}
	if tcpLn != nil {
		wasActive = true
		_ = tcpLn.Close()
	}
	if udpMgr != nil {
		wasActive = true
		udpMgr.Close()
	}
	return wasActive
}

func (c *ProxyConfigStats) resetCloseChan() chan struct{} {
	c.closeMu.Lock()
	defer c.closeMu.Unlock()
	ch := make(chan struct{})
	c.closeChan = ch
	return ch
}

func (c *ProxyConfigStats) closed() bool {
	c.closeMu.Lock()
	ch := c.closeChan
	c.closeMu.Unlock()
	if ch == nil {
		return true
	}
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// shouldRecordDeny rate limits whitelist deny records to one per source IP per
// minute so a scanner cannot turn every rejected packet into a database write.
func (c *ProxyConfigStats) shouldRecordDeny(ip string) bool {
	c.denyMu.Lock()
	defer c.denyMu.Unlock()
	if c.denyAt == nil {
		c.denyAt = make(map[string]time.Time)
	}
	if last, ok := c.denyAt[ip]; ok && time.Since(last) < time.Minute {
		return false
	}
	if len(c.denyAt) > 4096 {
		c.denyAt = make(map[string]time.Time)
	}
	c.denyAt[ip] = time.Now()
	return true
}

func (c *ProxyConfigStats) AddNetworkFlow(remoteToLocalBytes, localToRemoteBytes uint64) {
	c.flowLocalToRemote.Add(localToRemoteBytes)
	c.flowRemoteToLocal.Add(remoteToLocalBytes)
	c.dirty.Store(true)
}

func (c *ProxyConfigStats) AddConnectCount(nums uint64) {
	c.connectCount.Add(nums)
	c.dirty.Store(true)
}

func (c *ProxyConfigStats) AddConnectRejectedCount(nums uint64) {
	c.rejectCount.Add(nums)
	c.dirty.Store(true)
}

// snapshot returns a consistent copy of the config with atomically loaded
// counters, safe to hand to the database layer.
func (c *ProxyConfigStats) snapshot() *model.ProxyConfig {
	c.cfgMu.RLock()
	isWhiteListOn := c.IsWhiteListOn
	whiteCidrList := c.WhiteCidrList
	remark := c.Remark
	enabled := c.ProxyConfig.IsEnabled()
	preferP2P := c.ProxyConfig.IsPreferP2P()
	compress := c.ProxyConfig.IsCompress()
	bandwidthLimitKBps := c.BandwidthLimitKBps
	listenIP := c.ListenIP
	c.cfgMu.RUnlock()

	return &model.ProxyConfig{
		Model:                           c.ProxyConfig.Model,
		UserName:                        c.UserName,
		ZoneName:                        c.ZoneName,
		RemotePort:                      c.RemotePort,
		LocalAddr:                       c.LocalAddr,
		IsWhiteListOn:                   isWhiteListOn,
		WhiteCidrList:                   whiteCidrList,
		NetworkFlowRemoteToLocalInBytes: c.flowRemoteToLocal.Load(),
		NetworkFlowLocalToRemoteInBytes: c.flowLocalToRemote.Load(),
		ProxyConnectCount:               c.connectCount.Load(),
		ProxyConnectRejectCount:         c.rejectCount.Load(),
		ListenType:                      c.ListenType,
		ListenIP:                        listenIP,
		BandwidthLimitKBps:              bandwidthLimitKBps,
		Remark:                          remark,
		Enabled:                         model.BoolPtr(enabled),
		PreferP2P:                       model.BoolPtr(preferP2P),
		Compress:                        model.BoolPtr(compress),
	}
}

func (c *ProxyConfigStats) updateRemark(remark string) {
	c.cfgMu.Lock()
	c.Remark = remark
	c.cfgMu.Unlock()
	c.dirty.Store(true)
}

func (c *ProxyConfigStats) updateEnabled(enabled bool) {
	c.cfgMu.Lock()
	c.Enabled = model.BoolPtr(enabled)
	c.cfgMu.Unlock()
	c.dirty.Store(true)
}

func (c *ProxyConfigStats) updatePreferP2P(preferP2P bool) {
	c.cfgMu.Lock()
	c.PreferP2P = model.BoolPtr(preferP2P)
	c.cfgMu.Unlock()
	c.dirty.Store(true)
}

func (c *ProxyConfigStats) updateCompress(compress bool) {
	c.cfgMu.Lock()
	c.Compress = model.BoolPtr(compress)
	c.cfgMu.Unlock()
	c.dirty.Store(true)
}

func (c *ProxyConfigStats) isCompress() bool {
	c.cfgMu.RLock()
	defer c.cfgMu.RUnlock()
	return c.ProxyConfig.IsCompress()
}

func (c *ProxyConfigStats) updateBandwidthLimitKBps(kbps int) {
	if kbps < 0 {
		kbps = 0
	}
	c.cfgMu.Lock()
	c.BandwidthLimitKBps = kbps
	c.cfgMu.Unlock()
	c.dirty.Store(true)
}

func (c *ProxyConfigStats) bandwidthLimitKBps() int {
	c.cfgMu.RLock()
	defer c.cfgMu.RUnlock()
	return c.BandwidthLimitKBps
}

func (c *ProxyConfigStats) updateListenIP(listenIP string) {
	c.cfgMu.Lock()
	c.ListenIP = listenIP
	c.cfgMu.Unlock()
	c.dirty.Store(true)
}

// updateWhiteList stores the new whitelist settings under the config lock.
func (c *ProxyConfigStats) updateWhiteList(enable bool, cidrs string) {
	c.cfgMu.Lock()
	c.IsWhiteListOn = enable
	c.WhiteCidrList = cidrs
	c.cfgMu.Unlock()
	c.dirty.Store(true)
}

// flush persists the counters if they changed since the last flush.
func (c *ProxyConfigStats) flush() {
	if !c.dirty.Swap(false) {
		return
	}
	if err := config.Save(c.snapshot()); err != nil {
		c.dirty.Store(true)
	}
}
