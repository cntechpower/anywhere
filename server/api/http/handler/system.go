package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/cntechpower/anywhere/server/conf"
	tlsutil "github.com/cntechpower/anywhere/tls"
)

// SystemInfoJSON returns non-sensitive runtime status for the Web Console overview.
func (a *API) SystemInfoJSON(c *gin.Context) {
	p2pAddr := ""
	if a.server != nil {
		p2pAddr = a.server.P2PRendezvousAddr()
	}
	var agentCertExpiry, httpCertExpiry int64
	if cfg := conf.Current(); cfg != nil {
		if cfg.AgentSsl != nil && cfg.AgentSsl.CertFile != "" {
			if exp, err := tlsutil.CertExpiryUnix(cfg.AgentSsl.CertFile); err == nil {
				agentCertExpiry = int64(exp)
			}
		}
		if cfg.HttpSSL != nil && cfg.HttpSSL.CertFile != "" {
			if exp, err := tlsutil.CertExpiryUnix(cfg.HttpSSL.CertFile); err == nil {
				httpCertExpiry = int64(exp)
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"p2p_enabled":           p2pAddr != "",
		"p2p_rendezvous_addr":   p2pAddr,
		"agent_cert_expiry":     agentCertExpiry,
		"http_cert_expiry":      httpCertExpiry,
	})
}
