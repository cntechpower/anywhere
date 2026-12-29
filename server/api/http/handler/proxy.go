package handler

import (
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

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
	a.recordAudit(c, "proxy.toggle", strconv.FormatUint(uint64(id), 10), "enabled="+strconv.FormatBool(enabled))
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
	a.recordAudit(c, "proxy.remark", strconv.FormatUint(uint64(id), 10), remark)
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
	a.recordAudit(c, "proxy.p2p", strconv.FormatUint(uint64(id), 10), "prefer_p2p="+strconv.FormatBool(preferP2P))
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
	a.recordAudit(c, "proxy.compress", strconv.FormatUint(uint64(id), 10), "compress="+strconv.FormatBool(compress))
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
	a.recordAudit(c, "proxy.ratelimit", strconv.FormatUint(uint64(id), 10), "kbps="+strconv.Itoa(kbps))
	c.JSON(http.StatusOK, toProxyConfigView(updated))
}

func (a *API) SetProxyListenIPJSON(c *gin.Context) {
	id, err := parseProxyID(c.PostForm("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "data": err.Error()})
		return
	}
	listenIP := strings.TrimSpace(c.PostForm("listen_ip"))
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
	updated, err := a.server.SetProxyConfigListenIPById(id, listenIP)
	if err != nil {
		code := errorStatusCode(err)
		c.JSON(code, gin.H{"code": code, "data": err.Error()})
		return
	}
	a.recordAudit(c, "proxy.listen_ip", strconv.FormatUint(uint64(id), 10), "listen_ip="+updated.EffectiveListenIP())
	c.JSON(http.StatusOK, toProxyConfigView(updated))
}

func (a *API) ProbeProxyJSON(c *gin.Context) {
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
	reachable, latencyMs, agentID, _, perr := a.server.ProbeProxyById(id)
	resp := gin.H{
		"proxy_id":   id,
		"local_addr": pc.LocalAddr,
		"reachable":  reachable,
		"latency_ms": latencyMs,
		"agent_id":   agentID,
	}
	if perr != nil {
		resp["error"] = perr.Error()
	}
	c.JSON(http.StatusOK, resp)
}

func (a *API) GrantTempWhitelistJSON(c *gin.Context) {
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
	ip := strings.TrimSpace(c.PostForm("ip"))
	if ip == "" {
		ip = c.ClientIP()
	}
	ttlMinutes := 60
	if raw := strings.TrimSpace(c.PostForm("ttl_minutes")); raw != "" {
		n, perr := strconv.Atoi(raw)
		if perr != nil || n <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "data": "invalid ttl_minutes (must be > 0)"})
			return
		}
		ttlMinutes = n
	}
	updated, entry, err := a.server.GrantTempWhitelistById(id, ip, time.Duration(ttlMinutes)*time.Minute)
	if err != nil {
		code := errorStatusCode(err)
		c.JSON(code, gin.H{"code": code, "data": err.Error()})
		return
	}
	cidr := ip
	expiresAt := ""
	if entry != nil {
		cidr = entry.CIDR
		expiresAt = entry.ExpiresAt.UTC().Format(time.RFC3339)
	}
	a.recordAudit(c, "whitelist.temp_allow", strconv.FormatUint(uint64(id), 10), "cidr="+cidr+" ttl_min="+strconv.Itoa(ttlMinutes))
	c.JSON(http.StatusOK, gin.H{
		"proxy":      toProxyConfigView(updated),
		"cidr":       cidr,
		"expires_at": expiresAt,
	})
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
	a.recordAuditReq(params.HTTPRequest, "proxy.add", strconv.FormatUint(uint64(cfg.ID), 10), params.ZoneName+" :"+strconv.Itoa(cfg.RemotePort)+" -> "+cfg.LocalAddr)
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
		a.recordAuditReq(params.HTTPRequest, "proxy.delete", strconv.FormatInt(params.ID, 10), pc.ZoneName+" :"+strconv.Itoa(pc.RemotePort)+" -> "+pc.LocalAddr)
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
	a.recordAuditReq(params.HTTPRequest, "proxy.update", strconv.FormatUint(uint64(cfg.ID), 10), cfg.ZoneName+" :"+strconv.Itoa(cfg.RemotePort))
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
