package server

import (
	"fmt"

	"github.com/cntechpower/anywhere/dao/config"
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
