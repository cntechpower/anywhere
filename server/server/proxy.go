package server

import (
	"context"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/cntechpower/anywhere/dao/config"
	"github.com/cntechpower/anywhere/dao/whitelist"
	"github.com/cntechpower/anywhere/model"
	"github.com/cntechpower/anywhere/util"
)

func (s *Server) AddProxyConfig(userName, zoneName string, remotePort int, localAddr string, isWhiteListOn bool, whiteList, listenType string) error {
	_, err := s.AddProxyConfigAndReturn(userName, zoneName, remotePort, localAddr, isWhiteListOn, whiteList, listenType)
	return err
}

func (s *Server) AddProxyConfigAndReturn(userName, zoneName string, remotePort int, localAddr string, isWhiteListOn bool, whiteList, listenType string) (*model.ProxyConfig, error) {
	return s.AddProxyConfigAndReturnWithListenIP(userName, zoneName, remotePort, localAddr, isWhiteListOn, whiteList, listenType, "")
}

func (s *Server) AddProxyConfigAndReturnWithListenIP(userName, zoneName string, remotePort int, localAddr string, isWhiteListOn bool, whiteList, listenType, listenIP string) (*model.ProxyConfig, error) {
	cfg, err := model.NewProxyConfig(userName, zoneName, remotePort, localAddr, isWhiteListOn, whiteList, listenType)
	if err != nil {
		return nil, err
	}
	cfg.ListenIP = listenIP
	// Persist first so the row ID is known before the config is published to
	// readers; the embedded config must not be mutated after publication.
	if err := config.Save(cfg); err != nil {
		return nil, fmt.Errorf("save proxy config: %w", err)
	}
	if err := s.AddProxyConfigByModel(cfg); err != nil {
		_ = config.Remove(cfg.ID)
		return nil, err
	}
	return cfg, nil
}

func (s *Server) AddProxyConfigByModel(cfg *model.ProxyConfig) error {
	z, ok := s.getZone(cfg.UserName, cfg.ZoneName)
	if !ok {
		return fmt.Errorf("zone %s of user %s does not exist", cfg.ZoneName, cfg.UserName)
	}
	return z.AddProxyConfig(cfg)
}

func (s *Server) RemoveProxyConfig(userName, zoneName string, remotePort int, localAddr string) error {
	if err := util.CheckAddrValid(localAddr); err != nil {
		return fmt.Errorf("%w: invalid localAddr %s: %v", model.ErrInvalidArgument, localAddr, err)
	}
	if z, ok := s.getZone(userName, zoneName); ok {
		if err := z.RemoveProxyConfig(remotePort, localAddr); err != nil {
			return err
		}
	} else {
		return fmt.Errorf("%w: zone %s of user %s does not exist", model.ErrNotFound, zoneName, userName)
	}
	return config.RemoveByKey(userName, zoneName, remotePort, localAddr)
}

func (s *Server) RemoveProxyConfigById(id uint) error {
	pc, err := config.GetById(int64(id))
	if err != nil {
		return fmt.Errorf("%w: %v", model.ErrNotFound, err)
	}
	if z, ok := s.getZone(pc.UserName, pc.ZoneName); ok {
		if err := z.RemoveProxyConfig(pc.RemotePort, pc.LocalAddr); err != nil {
			return err
		}
	}
	return config.Remove(uint(id))
}

func (s *Server) SetProxyConfigEnabledById(id uint, enabled bool) (*model.ProxyConfig, error) {
	pc, err := config.GetById(int64(id))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", model.ErrNotFound, err)
	}
	if z, ok := s.getZone(pc.UserName, pc.ZoneName); ok {
		if err := z.SetProxyConfigEnabled(pc.RemotePort, pc.LocalAddr, enabled); err != nil {
			return nil, err
		}
	}
	if err := config.UpdateEnabled(id, enabled); err != nil {
		return nil, err
	}
	return config.GetById(int64(id))
}

func (s *Server) UpdateProxyConfigRemarkById(id uint, remark string) (*model.ProxyConfig, error) {
	pc, err := config.GetById(int64(id))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", model.ErrNotFound, err)
	}
	if z, ok := s.getZone(pc.UserName, pc.ZoneName); ok {
		if err := z.SetProxyConfigRemark(pc.RemotePort, pc.LocalAddr, remark); err != nil {
			return nil, err
		}
	}
	if err := config.UpdateRemark(id, remark); err != nil {
		return nil, err
	}
	return config.GetById(int64(id))
}

func (s *Server) SetProxyConfigPreferP2PById(id uint, preferP2P bool) (*model.ProxyConfig, error) {
	pc, err := config.GetById(int64(id))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", model.ErrNotFound, err)
	}
	if z, ok := s.getZone(pc.UserName, pc.ZoneName); ok {
		if err := z.SetProxyConfigPreferP2P(pc.RemotePort, pc.LocalAddr, preferP2P); err != nil {
			return nil, err
		}
	}
	if err := config.UpdatePreferP2P(id, preferP2P); err != nil {
		return nil, err
	}
	return config.GetById(int64(id))
}

func (s *Server) SetProxyConfigCompressById(id uint, compress bool) (*model.ProxyConfig, error) {
	pc, err := config.GetById(int64(id))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", model.ErrNotFound, err)
	}
	if z, ok := s.getZone(pc.UserName, pc.ZoneName); ok {
		if err := z.SetProxyConfigCompress(pc.RemotePort, pc.LocalAddr, compress); err != nil {
			return nil, err
		}
	}
	if err := config.UpdateCompress(id, compress); err != nil {
		return nil, err
	}
	return config.GetById(int64(id))
}

func (s *Server) SetProxyConfigBandwidthLimitById(id uint, kbps int) (*model.ProxyConfig, error) {
	if kbps < 0 {
		return nil, fmt.Errorf("%w: bandwidth_limit_kbps must be >= 0", model.ErrInvalidArgument)
	}
	pc, err := config.GetById(int64(id))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", model.ErrNotFound, err)
	}
	if z, ok := s.getZone(pc.UserName, pc.ZoneName); ok {
		if err := z.SetProxyConfigBandwidthLimit(pc.RemotePort, pc.LocalAddr, kbps); err != nil {
			return nil, err
		}
	}
	if err := config.UpdateBandwidthLimitKBps(id, kbps); err != nil {
		return nil, err
	}
	return config.GetById(int64(id))
}

func (s *Server) SetProxyConfigListenIPById(id uint, listenIP string) (*model.ProxyConfig, error) {
	listenIP = strings.TrimSpace(listenIP)
	if listenIP != "" && net.ParseIP(listenIP) == nil {
		return nil, fmt.Errorf("%w: invalid listen_ip %q", model.ErrInvalidArgument, listenIP)
	}
	pc, err := config.GetById(int64(id))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", model.ErrNotFound, err)
	}
	if z, ok := s.getZone(pc.UserName, pc.ZoneName); ok {
		if err := z.SetProxyConfigListenIP(pc.RemotePort, pc.LocalAddr, listenIP); err != nil {
			return nil, err
		}
	}
	if err := config.UpdateListenIP(id, listenIP); err != nil {
		return nil, err
	}
	return config.GetById(int64(id))
}

func (s *Server) ProbeProxyById(id uint) (reachable bool, latencyMs int64, agentID string, pc *model.ProxyConfig, err error) {
	pc, err = config.GetById(int64(id))
	if err != nil {
		return false, 0, "", nil, fmt.Errorf("%w: %v", model.ErrNotFound, err)
	}
	z, ok := s.getZone(pc.UserName, pc.ZoneName)
	if !ok {
		return false, 0, "", pc, fmt.Errorf("%w: zone %s is offline", model.ErrConflict, pc.ZoneName)
	}
	reachable, latencyMs, agentID, err = z.ProbeProxy(context.Background(), pc.RemotePort, pc.LocalAddr)
	return reachable, latencyMs, agentID, pc, err
}

// GrantTempWhitelistById adds a CIDR entry with an expiration TTL to a proxy rule.
func (s *Server) GrantTempWhitelistById(id uint, cidr string, ttl time.Duration) (*model.ProxyConfig, *model.TempWhitelistEntry, error) {
	cidr = normalizeWhitelistCIDR(cidr)
	if cidr == "" {
		return nil, nil, fmt.Errorf("%w: invalid ip/cidr", model.ErrInvalidArgument)
	}
	if ttl <= 0 {
		ttl = time.Hour
	}
	if ttl > 7*24*time.Hour {
		ttl = 7 * 24 * time.Hour
	}
	pc, err := config.GetById(int64(id))
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", model.ErrNotFound, err)
	}
	nextList := addCIDRToList(pc.WhiteCidrList, cidr)
	updated, err := s.UpdateProxyConfigWhiteList(pc.UserName, pc.ZoneName, pc.RemotePort, pc.LocalAddr, nextList, true)
	if err != nil {
		return nil, nil, err
	}
	entry, err := whitelist.AddTemp(id, cidr, time.Now().Add(ttl))
	if err != nil {
		return updated, nil, err
	}
	return updated, entry, nil
}

// CleanupExpiredTempWhitelists removes expired temporary CIDR entries from their rules.
func (s *Server) CleanupExpiredTempWhitelists() (int, error) {
	now := time.Now()
	expired, err := whitelist.ListExpiredTemp(now)
	if err != nil || len(expired) == 0 {
		return 0, err
	}
	removed := 0
	for _, entry := range expired {
		pc, gerr := config.GetById(int64(entry.ProxyID))
		if gerr == nil && pc != nil {
			// Only remove the CIDR if no other active temp entry still grants it.
			active, _ := whitelist.ListTempByProxy(entry.ProxyID, now)
			stillActive := false
			for _, a := range active {
				if a.CIDR == entry.CIDR {
					stillActive = true
					break
				}
			}
			if !stillActive {
				nextList := removeCIDRFromList(pc.WhiteCidrList, entry.CIDR)
				if nextList != pc.WhiteCidrList {
					_, _ = s.UpdateProxyConfigWhiteList(pc.UserName, pc.ZoneName, pc.RemotePort, pc.LocalAddr, nextList, pc.IsWhiteListOn)
				}
			}
		}
		if derr := whitelist.DeleteTemp(entry.ID); derr == nil {
			removed++
		}
	}
	return removed, nil
}

func normalizeWhitelistCIDR(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if _, _, err := net.ParseCIDR(raw); err == nil {
		return raw
	}
	ip := net.ParseIP(raw)
	if ip == nil {
		return ""
	}
	if ip.To4() != nil {
		return ip.String() + "/32"
	}
	return ip.String() + "/128"
}

func addCIDRToList(list, cidr string) string {
	parts := splitCIDRs(list)
	for _, p := range parts {
		if p == cidr {
			return strings.Join(parts, ",")
		}
	}
	parts = append(parts, cidr)
	return strings.Join(parts, ",")
}

func removeCIDRFromList(list, cidr string) string {
	parts := splitCIDRs(list)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != cidr {
			out = append(out, p)
		}
	}
	return strings.Join(out, ",")
}

func splitCIDRs(list string) []string {
	raw := strings.Split(list, ",")
	out := make([]string, 0, len(raw))
	for _, s := range raw {
		if t := strings.TrimSpace(s); t != "" {
			out = append(out, t)
		}
	}
	return out
}
