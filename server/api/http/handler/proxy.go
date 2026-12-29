package handler

import (
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/cntechpower/anywhere/dao/config"
	"github.com/cntechpower/anywhere/model"
	"github.com/cntechpower/anywhere/server/api/http/api/models"
	v1 "github.com/cntechpower/anywhere/server/api/http/api/restapi/operations"
	"github.com/cntechpower/anywhere/util"
)

// ProxyConfigView extends the generated swagger model with remark and enabled
// fields without requiring a swagger code regeneration.
type ProxyConfigView struct {
	ID                              int64  `json:"id"`
	UserName                        string `json:"user_name"`
	ZoneName                        string `json:"zone_name"`
	RemotePort                      int64  `json:"remote_port"`
	LocalAddr                       string `json:"local_addr"`
	IsWhitelistOn                   bool   `json:"is_whitelist_on"`
	WhitelistIps                    string `json:"whitelist_ips"`
	ListenType                      string `json:"listen_type"`
	ListenIP                        string `json:"listen_ip,omitempty"`
	BandwidthLimitKBps              int    `json:"bandwidth_limit_kbps,omitempty"`
	NetworkFlowLocalToRemoteInBytes int64  `json:"network_flow_local_to_remote_in_bytes"`
	NetworkFlowRemoteToLocalInBytes int64  `json:"network_flow_remote_to_local_in_bytes"`
	ProxyConnectCount               int64  `json:"proxy_connect_count"`
	ProxyConnectRejectCount         int64  `json:"proxy_connect_reject_count"`
	Remark                          string `json:"remark"`
	Enabled                         bool   `json:"enabled"`
	PreferP2P                       bool   `json:"prefer_p2p"`
	Compress                        bool   `json:"compress"`
}

func toProxyConfigView(p *model.ProxyConfig) ProxyConfigView {
	return ProxyConfigView{
		ID:                              int64(p.ID),
		UserName:                        p.UserName,
		ZoneName:                        p.ZoneName,
		RemotePort:                      int64(p.RemotePort),
		LocalAddr:                       p.LocalAddr,
		IsWhitelistOn:                   p.IsWhiteListOn,
		WhitelistIps:                    p.WhiteCidrList,
		ListenType:                      p.ListenType,
		ListenIP:                        p.ListenIP,
		BandwidthLimitKBps:              p.BandwidthLimitKBps,
		NetworkFlowLocalToRemoteInBytes: int64(p.NetworkFlowLocalToRemoteInBytes),
		NetworkFlowRemoteToLocalInBytes: int64(p.NetworkFlowRemoteToLocalInBytes),
		ProxyConnectCount:               int64(p.ProxyConnectCount),
		ProxyConnectRejectCount:         int64(p.ProxyConnectRejectCount),
		Remark:                          p.Remark,
		Enabled:                         p.IsEnabled(),
		PreferP2P:                       p.IsPreferP2P(),
		Compress:                        p.IsCompress(),
	}
}

func (a *API) ListProxyJSON(c *gin.Context) {
	scoped, restricted := a.scopedUser(c.Request)
	configs := a.server.ListProxyConfigs()
	res := make([]ProxyConfigView, 0, len(configs))
	for _, cfg := range configs {
		if restricted && cfg.UserName != scoped {
			continue
		}
		res = append(res, toProxyConfigView(cfg))
	}
	c.JSON(http.StatusOK, res)
}

func parseProxyID(raw string) (uint, error) {
	idVal, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 32)
	if err != nil || idVal == 0 || idVal > math.MaxInt32 {
		return 0, fmt.Errorf("invalid id")
	}
	return uint(idVal), nil
}

func (a *API) ToggleProxyJSON(c *gin.Context) {
	id, err := parseProxyID(c.PostForm("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "data": err.Error()})
		return
	}
	enabled, err := strconv.ParseBool(strings.TrimSpace(c.PostForm("enabled")))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "data": "invalid enabled value"})
		return
	}
	pc, err := config.GetById(int64(id))
	if err != nil {
		code := errorStatusCode(err)
		c.JSON(code, gin.H{"code": code, "data": err.Error()})
		return
	}
	if err := a.authorizeUser(c.Request, pc.UserName); err != nil {
		code := errorStatusCode(err)
		c.JSON(code, gin.H{"code": code, "data": err.Error()})
		return
	}
	updated, err := a.server.SetProxyConfigEnabledById(id, enabled)
	if err != nil {
		code := errorStatusCode(err)
		c.JSON(code, gin.H{"code": code, "data": err.Error()})
		return
	}
	c.JSON(http.StatusOK, toProxyConfigView(updated))
}

func (a *API) UpdateProxyRemarkJSON(c *gin.Context) {
	id, err := parseProxyID(c.PostForm("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "data": err.Error()})
		return
	}
	remark := strings.TrimSpace(c.PostForm("remark"))
	pc, err := config.GetById(int64(id))
	if err != nil {
		code := errorStatusCode(err)
		c.JSON(code, gin.H{"code": code, "data": err.Error()})
		return
	}
	if err := a.authorizeUser(c.Request, pc.UserName); err != nil {
		code := errorStatusCode(err)
		c.JSON(code, gin.H{"code": code, "data": err.Error()})
		return
	}
	updated, err := a.server.UpdateProxyConfigRemarkById(id, remark)
	if err != nil {
		code := errorStatusCode(err)
		c.JSON(code, gin.H{"code": code, "data": err.Error()})
		return
	}
	c.JSON(http.StatusOK, toProxyConfigView(updated))
}

func (a *API) SetProxyPreferP2PJSON(c *gin.Context) {
	id, err := parseProxyID(c.PostForm("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "data": err.Error()})
		return
	}
	preferP2P, err := strconv.ParseBool(strings.TrimSpace(c.PostForm("prefer_p2p")))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "data": "invalid prefer_p2p value"})
		return
	}
	pc, err := config.GetById(int64(id))
	if err != nil {
		code := errorStatusCode(err)
		c.JSON(code, gin.H{"code": code, "data": err.Error()})
		return
	}
	if err := a.authorizeUser(c.Request, pc.UserName); err != nil {
		code := errorStatusCode(err)
		c.JSON(code, gin.H{"code": code, "data": err.Error()})
		return
	}
	updated, err := a.server.SetProxyConfigPreferP2PById(id, preferP2P)
	if err != nil {
		code := errorStatusCode(err)
		c.JSON(code, gin.H{"code": code, "data": err.Error()})
		return
	}
	c.JSON(http.StatusOK, toProxyConfigView(updated))
}

func (a *API) SetProxyCompressJSON(c *gin.Context) {
	id, err := parseProxyID(c.PostForm("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "data": err.Error()})
		return
	}
	compress, err := strconv.ParseBool(strings.TrimSpace(c.PostForm("compress")))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "data": "invalid compress value"})
		return
	}
	pc, err := config.GetById(int64(id))
	if err != nil {
		code := errorStatusCode(err)
		c.JSON(code, gin.H{"code": code, "data": err.Error()})
		return
	}
	if err := a.authorizeUser(c.Request, pc.UserName); err != nil {
		code := errorStatusCode(err)
		c.JSON(code, gin.H{"code": code, "data": err.Error()})
		return
	}
	updated, err := a.server.SetProxyConfigCompressById(id, compress)
	if err != nil {
		code := errorStatusCode(err)
		c.JSON(code, gin.H{"code": code, "data": err.Error()})
		return
	}
	c.JSON(http.StatusOK, toProxyConfigView(updated))
}

func (a *API) SetProxyBandwidthLimitJSON(c *gin.Context) {
	id, err := parseProxyID(c.PostForm("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "data": err.Error()})
		return
	}
	raw := strings.TrimSpace(c.PostForm("bandwidth_limit_kbps"))
	kbps, err := strconv.Atoi(raw)
	if err != nil || kbps < 0 {
		c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "data": "invalid bandwidth_limit_kbps value (must be integer >= 0)"})
		return
	}
	pc, err := config.GetById(int64(id))
	if err != nil {
		code := errorStatusCode(err)
		c.JSON(code, gin.H{"code": code, "data": err.Error()})
		return
	}
	if err := a.authorizeUser(c.Request, pc.UserName); err != nil {
		code := errorStatusCode(err)
		c.JSON(code, gin.H{"code": code, "data": err.Error()})
		return
	}
	updated, err := a.server.SetProxyConfigBandwidthLimitById(id, kbps)
	if err != nil {
		code := errorStatusCode(err)
		c.JSON(code, gin.H{"code": code, "data": err.Error()})
		return
	}
	c.JSON(http.StatusOK, toProxyConfigView(updated))
}

func (a *API) DialProxyP2PJSON(c *gin.Context) {
	id, err := parseProxyID(c.PostForm("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "data": err.Error()})
		return
	}
	pc, err := config.GetById(int64(id))
	if err != nil {
		code := errorStatusCode(err)
		c.JSON(code, gin.H{"code": code, "data": err.Error()})
		return
	}
	if err := a.authorizeUser(c.Request, pc.UserName); err != nil {
		code := errorStatusCode(err)
		c.JSON(code, gin.H{"code": code, "data": err.Error()})
		return
	}
	msg, err := a.server.RequestP2PPunchById(c.Request.Context(), id, c.ClientIP())
	if err != nil {
		code := errorStatusCode(err)
		c.JSON(code, gin.H{"code": code, "data": err.Error()})
		return
	}
	c.JSON(http.StatusOK, msg)
}

func (a *API) ListProxyV1(r *http.Request) ([]*models.ProxyConfig, error) {
	res := make([]*models.ProxyConfig, 0)
	scoped, restricted := a.scopedUser(r)
	configs := a.server.ListProxyConfigs()
	for _, cfg := range configs {
		if restricted && cfg.UserName != scoped {
			continue
		}
		res = append(res, toAPIConfig(cfg))
	}
	return res, nil
}

func (a *API) AddProxyConfigV1(params v1.PostV1ProxyAddParams) (*models.ProxyConfig, error) {
	if err := a.authorizeUser(params.HTTPRequest, params.UserName); err != nil {
		return nil, err
	}
	whiteListIps := util.StringNvl(params.WhiteListIps)
	listenIP := ""
	if params.HTTPRequest != nil {
		listenIP = strings.TrimSpace(params.HTTPRequest.FormValue("listen_ip"))
	}
	cfg, err := a.server.AddProxyConfigAndReturnWithListenIP(
		params.UserName, params.ZoneName, int(params.RemotePort), params.LocalAddr,
		params.WhiteListEnable, whiteListIps, util.StringNvl(params.ListenType), listenIP,
	)
	if err != nil {
		return nil, err
	}
	if params.HTTPRequest != nil {
		if remark := strings.TrimSpace(params.HTTPRequest.FormValue("remark")); remark != "" {
			if updated, rerr := a.server.UpdateProxyConfigRemarkById(cfg.ID, remark); rerr == nil {
				cfg = updated
			}
		}
		if raw := strings.TrimSpace(params.HTTPRequest.FormValue("prefer_p2p")); raw != "" {
			if prefer, perr := strconv.ParseBool(raw); perr == nil {
				if updated, rerr := a.server.SetProxyConfigPreferP2PById(cfg.ID, prefer); rerr == nil {
					cfg = updated
				}
			}
		}
		if raw := strings.TrimSpace(params.HTTPRequest.FormValue("compress")); raw != "" {
			if comp, cerr := strconv.ParseBool(raw); cerr == nil {
				if updated, rerr := a.server.SetProxyConfigCompressById(cfg.ID, comp); rerr == nil {
					cfg = updated
				}
			}
		}
		if raw := strings.TrimSpace(params.HTTPRequest.FormValue("bandwidth_limit_kbps")); raw != "" {
			if kbps, kerr := strconv.Atoi(raw); kerr == nil && kbps >= 0 {
				if updated, rerr := a.server.SetProxyConfigBandwidthLimitById(cfg.ID, kbps); rerr == nil {
					cfg = updated
				}
			}
		}
	}
	return toAPIConfig(cfg), nil
}

func (a *API) PostV1ProxyDeleteHandler(params v1.PostV1ProxyDeleteParams) (res *models.GenericResponse, err error) {
	res = &models.GenericResponse{}
	pc, err := config.GetById(params.ID)
	if err != nil {
		return nil, err
	}
	if err := a.authorizeUser(params.HTTPRequest, pc.UserName); err != nil {
		return nil, err
	}
	err = a.server.RemoveProxyConfigById(uint(params.ID))
	if err == nil {
		res.Code = http.StatusOK
		res.Message = "OK"
	}
	return
}

func (a *API) UpdateProxyConfigV1(params v1.PostV1ProxyUpdateParams) (*models.ProxyConfig, error) {
	if err := a.authorizeUser(params.HTTPRequest, params.UserName); err != nil {
		return nil, err
	}
	cfg, err := a.server.UpdateProxyConfigWhiteList(
		params.UserName, params.ZoneName, int(util.Int64Nvl(params.RemotePort)),
		params.LocalAddr, util.StringNvl(params.WhiteListIps), util.BoolNvl(params.WhiteListEnable),
	)
	if err != nil {
		return nil, err
	}
	if params.HTTPRequest != nil {
		if remark := strings.TrimSpace(params.HTTPRequest.FormValue("remark")); remark != "" {
			if updated, rerr := a.server.UpdateProxyConfigRemarkById(cfg.ID, remark); rerr == nil {
				cfg = updated
			}
		}
		if raw := strings.TrimSpace(params.HTTPRequest.FormValue("prefer_p2p")); raw != "" {
			if prefer, perr := strconv.ParseBool(raw); perr == nil {
				if updated, rerr := a.server.SetProxyConfigPreferP2PById(cfg.ID, prefer); rerr == nil {
					cfg = updated
				}
			}
		}
		if raw := strings.TrimSpace(params.HTTPRequest.FormValue("compress")); raw != "" {
			if comp, cerr := strconv.ParseBool(raw); cerr == nil {
				if updated, rerr := a.server.SetProxyConfigCompressById(cfg.ID, comp); rerr == nil {
					cfg = updated
				}
			}
		}
		if raw := strings.TrimSpace(params.HTTPRequest.FormValue("bandwidth_limit_kbps")); raw != "" {
			if kbps, kerr := strconv.Atoi(raw); kerr == nil && kbps >= 0 {
				if updated, rerr := a.server.SetProxyConfigBandwidthLimitById(cfg.ID, kbps); rerr == nil {
					cfg = updated
				}
			}
		}
	}
	return toAPIConfig(cfg), nil
}

func (a *API) ListZonesV1(params v1.GetV1ZoneListParams) []*models.Zone {
	res := make([]*models.Zone, 0)
	scoped, restricted := a.scopedUser(params.HTTPRequest)
	for _, z := range a.server.ListZones() {
		if restricted && z.UserName != scoped {
			continue
		}
		res = append(res, &models.Zone{
			UserName:   z.UserName,
			ZoneName:   z.ZoneName,
			AgentCount: z.AgentsCount,
		})
	}
	return res
}
