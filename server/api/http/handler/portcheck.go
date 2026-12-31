package handler

import (
	"crypto/rand"
	"math/big"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/cntechpower/anywhere/dao/config"
	"github.com/cntechpower/anywhere/model"
)

// PortCheckResult describes whether a remote port can be bound safely.
type PortCheckResult struct {
	Available       bool   `json:"available"`
	Port            int    `json:"port"`
	Protocol        string `json:"protocol"`
	ListenIP        string `json:"listen_ip"`
	Reason          string `json:"reason,omitempty"`
	ConflictProxyID uint   `json:"conflict_proxy_id,omitempty"`
	ConflictPaused  bool   `json:"conflict_paused,omitempty"`
	SuggestedPort   int    `json:"suggested_port,omitempty"`
}

func canBindPort(protocol, listenIP string, port int) bool {
	addr := net.JoinHostPort(listenIP, strconv.Itoa(port))
	if protocol == model.ListenTypeUDP {
		pc, err := net.ListenPacket("udp", addr)
		if err != nil {
			return false
		}
		_ = pc.Close()
		return true
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

func pickFreePort(protocol, listenIP string, reserved map[int]bool) int {
	const minPort, maxPort = 10000, 60000
	span := big.NewInt(maxPort - minPort)
	for i := 0; i < 64; i++ {
		n, err := rand.Int(rand.Reader, span)
		if err != nil {
			break
		}
		p := minPort + int(n.Int64())
		if reserved[p] {
			continue
		}
		if canBindPort(protocol, listenIP, p) {
			return p
		}
	}
	return 0
}

// CheckPortJSON handles GET /api/v1/proxy/port/check?port=8080&protocol=tcp&listen_ip=0.0.0.0.
// When port is omitted or 0, it picks and returns an available suggested_port.
func (a *API) CheckPortJSON(c *gin.Context) {
	protocol := strings.ToLower(strings.TrimSpace(c.Query("protocol")))
	if protocol == "" {
		protocol = model.ListenTypeTCP
	}
	if protocol != model.ListenTypeTCP && protocol != model.ListenTypeUDP {
		c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "data": "protocol must be tcp or udp"})
		return
	}
	listenIP := strings.TrimSpace(c.Query("listen_ip"))
	if listenIP == "" {
		listenIP = "0.0.0.0"
	}
	if net.ParseIP(listenIP) == nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "data": "invalid listen_ip"})
		return
	}

	port := 0
	if raw := strings.TrimSpace(c.Query("port")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || n > 65535 {
			c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "data": "port must be between 1 and 65535"})
			return
		}
		port = n
	}

	reserved := make(map[int]bool)
	var conflict *model.ProxyConfig
	_ = config.Iterator(func(cfg *model.ProxyConfig) {
		if cfg == nil {
			return
		}
		cfgProto := strings.ToLower(cfg.ListenType)
		if cfgProto == "" {
			cfgProto = model.ListenTypeTCP
		}
		if cfgProto != protocol {
			return
		}
		reserved[cfg.RemotePort] = true
		if port > 0 && cfg.RemotePort == port && conflict == nil {
			conflict = cfg
		}
	})

	if port == 0 {
		suggested := pickFreePort(protocol, listenIP, reserved)
		c.JSON(http.StatusOK, PortCheckResult{
			Available:     suggested > 0,
			Port:          suggested,
			Protocol:      protocol,
			ListenIP:      listenIP,
			SuggestedPort: suggested,
		})
		return
	}

	res := PortCheckResult{
		Available: true,
		Port:      port,
		Protocol:  protocol,
		ListenIP:  listenIP,
	}
	if conflict != nil {
		res.Available = false
		res.ConflictProxyID = conflict.ID
		res.ConflictPaused = !conflict.IsEnabled()
		if res.ConflictPaused {
			res.Reason = "port is reserved by a paused proxy rule"
		} else {
			res.Reason = "port is already used by an existing proxy rule"
		}
		res.SuggestedPort = pickFreePort(protocol, listenIP, reserved)
		c.JSON(http.StatusOK, res)
		return
	}
	if !canBindPort(protocol, listenIP, port) {
		res.Available = false
		res.Reason = "address already in use by another process"
		res.SuggestedPort = pickFreePort(protocol, listenIP, reserved)
	}
	c.JSON(http.StatusOK, res)
}
