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
	cfg, err := model.NewProxyConfig(userName, zoneName, remotePort, localAddr, isWhiteListOn, whiteList, listenType)
	if err != nil {
		return nil, err
	}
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
