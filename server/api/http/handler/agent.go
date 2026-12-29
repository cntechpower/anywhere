package handler

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/cntechpower/anywhere/server/api/http/api/models"
)

type agentListView struct {
	UserName         string `json:"userName"`
	ZoneName         string `json:"zoneName"`
	AgentAdminAddr   string `json:"agentAdminAddr"`
	AgentID          string `json:"agentId"`
	LastAckSend      string `json:"lastAckSend"`
	LastAckRcv       string `json:"lastAckRcv"`
	ProxyConfigCount int64  `json:"proxyConfigCount"`
	LastRTTMs        int64  `json:"lastRttMs"`
	MuxSessions      int    `json:"muxSessions"`
}

func (a *API) ListAgentJSON(c *gin.Context) {
	scoped, restricted := a.scopedUser(c.Request)
	agents := a.server.ListAgentInfo()
	res := make([]agentListView, 0, len(agents))
	for _, agent := range agents {
		if restricted && agent.UserName != scoped {
			continue
		}
		res = append(res, agentListView{
			UserName:         agent.UserName,
			ZoneName:         agent.ZoneName,
			AgentAdminAddr:   agent.RemoteAddr,
			AgentID:          agent.Id,
			LastAckSend:      agent.LastAckSend.UTC().Format(time.RFC3339),
			LastAckRcv:       agent.LastAckRcv.UTC().Format(time.RFC3339),
			ProxyConfigCount: int64(agent.ProxyConfigCount),
			LastRTTMs:        agent.LastRTTMs,
			MuxSessions:      agent.MuxSessions,
		})
	}
	c.JSON(http.StatusOK, res)
}

func (a *API) ListAgentV1(r *http.Request) ([]*models.AgentListInfo, error) {
	res := make([]*models.AgentListInfo, 0)
	scoped, restricted := a.scopedUser(r)
	agents := a.server.ListAgentInfo()
	for _, agent := range agents {
		if restricted && agent.UserName != scoped {
			continue
		}
		info := &models.AgentListInfo{
			UserName:         agent.UserName,
			ZoneName:         agent.ZoneName,
			AgentAdminAddr:   agent.RemoteAddr,
			AgentID:          agent.Id,
			LastAckSend:      agent.LastAckSend.UTC().Format(time.RFC3339),
			LastAckRcv:       agent.LastAckRcv.UTC().Format(time.RFC3339),
			ProxyConfigCount: int64(agent.ProxyConfigCount),
		}
		res = append(res, info)
	}
	return res, nil
}
