package handler

import (
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	auditDao "github.com/cntechpower/anywhere/dao/audit"
	"github.com/cntechpower/anywhere/internal/log"
	"github.com/cntechpower/anywhere/model"
)

func (a *API) recordAudit(c *gin.Context, action, target, detail string) {
	if c == nil {
		return
	}
	a.recordAuditReq(c.Request, action, target, detail)
}

func (a *API) recordAuditReq(r *http.Request, action, target, detail string) {
	userName, authType, _ := authMetaFromRequest(r)
	clientIP := ""
	if r != nil {
		host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
		if err == nil {
			clientIP = host
		} else {
			clientIP = r.RemoteAddr
		}
	}
	entry := &model.AuditLog{
		UserName: userName,
		AuthType: authType,
		Action:   action,
		Target:   target,
		Detail:   detail,
		ClientIP: clientIP,
	}
	if err := auditDao.Record(entry); err != nil {
		log.NewHeader("audit").Warn("record audit log failed", "action", action, "target", target, "error", err)
	}
}

func (a *API) ListAuditJSON(c *gin.Context) {
	limit := 100
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	userFilter := ""
	if scoped, restricted := a.scopedUser(c.Request); restricted {
		userFilter = scoped
	}
	items, err := auditDao.List(userFilter, limit)
	if err != nil {
		code := errorStatusCode(err)
		c.JSON(code, gin.H{"code": code, "data": err.Error()})
		return
	}
	c.JSON(http.StatusOK, items)
}
