package metrics

import (
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const namespace = "anywhere"

var (
	// TunnelActiveConnections tracks currently open TCP tunnels and UDP sessions.
	TunnelActiveConnections = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: namespace,
		Name:      "tunnel_active_connections",
		Help:      "Current number of active tunnel connections or UDP sessions.",
	}, []string{"user", "zone", "port", "protocol"})

	// TunnelConnectionsTotal counts tunnel connection attempts by outcome.
	TunnelConnectionsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: namespace,
		Name:      "tunnel_connections_total",
		Help:      "Total number of tunnel connection attempts by result (accepted, rejected_whitelist, rejected_limit, failed_backend).",
	}, []string{"user", "zone", "port", "protocol", "result"})

	// ProxyConfigsActive tracks the number of active proxy rules per zone and protocol.
	ProxyConfigsActive = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: namespace,
		Name:      "proxy_configs_active",
		Help:      "Current number of active proxy configurations.",
	}, []string{"user", "zone", "protocol"})

	// TunnelSetupDuration observes how long it takes to establish a tunnel to an agent.
	TunnelSetupDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: namespace,
		Name:      "tunnel_setup_duration_seconds",
		Help:      "Latency of establishing a tunnel stream or pooled connection to an agent.",
		Buckets:   []float64{0.0005, 0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5},
	}, []string{"zone", "mode"})

	// TunnelBytesTotal counts bytes transferred through tunnels.
	TunnelBytesTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: namespace,
		Name:      "tunnel_bytes_total",
		Help:      "Total bytes transferred through tunnels.",
	}, []string{"user", "zone", "port", "protocol", "direction"})

	// PoolRequestsTotal counts connection pool get outcomes.
	PoolRequestsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: namespace,
		Name:      "pool_requests_total",
		Help:      "Total number of connection pool Get requests by result.",
	}, []string{"zone", "result"})

	// AgentOnline tracks whether an agent control connection is registered (1) or removed (0).
	AgentOnline = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: namespace,
		Name:      "agent_online",
		Help:      "Whether an agent is currently connected to the server (1=online, 0=offline).",
	}, []string{"user", "zone", "agent_id"})

	// AgentMuxSessions tracks active yamux sessions per agent on the server.
	AgentMuxSessions = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: namespace,
		Name:      "agent_mux_sessions",
		Help:      "Current number of active yamux sessions per agent.",
	}, []string{"user", "zone", "agent_id"})

	// AgentHeartbeatInterval observes the time elapsed between consecutive heartbeats received by the server.
	AgentHeartbeatInterval = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: namespace,
		Name:      "agent_heartbeat_interval_seconds",
		Help:      "Observed interval between consecutive agent heartbeats received by the server.",
		Buckets:   []float64{0.5, 0.9, 1.0, 1.1, 1.25, 1.5, 2, 5, 10, 30},
	}, []string{"user", "zone", "agent_id"})

	// AuthAttemptsTotal counts management console and API authentication attempts.
	AuthAttemptsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: namespace,
		Name:      "auth_attempts_total",
		Help:      "Total authentication attempts by method (cookie, token, ed25519) and result (ok, fail, forbidden, rate_limited).",
	}, []string{"method", "result"})

	// ConfigReloadsTotal counts SIGHUP hot-reload operations.
	ConfigReloadsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: namespace,
		Name:      "config_reloads_total",
		Help:      "Total number of SIGHUP hot-reload attempts by target (config, tls) and result (ok, error).",
	}, []string{"target", "result"})

	// P2PPunchTotal counts P2P hole-punching signaling outcomes.
	P2PPunchTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: namespace,
		Name:      "p2p_punch_total",
		Help:      "Total number of P2P hole-punch requests by zone and result (requested, rejected_whitelist, rejected_no_agent, error).",
	}, []string{"zone", "result"})

	// TLSCertExpirySeconds exports the NotAfter unix timestamp of loaded TLS certificates.
	TLSCertExpirySeconds = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: namespace,
		Name:      "tls_cert_expiry_seconds",
		Help:      "Unix timestamp when the loaded TLS certificate expires.",
	}, []string{"cert"})

	// AgentReconnectsTotal counts agent admin connection reconnects on the server.
	AgentReconnectsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: namespace,
		Name:      "agent_reconnects_total",
		Help:      "Total number of agent control-plane reconnects.",
	}, []string{"user", "zone", "agent_id"})

	// AgentHeartbeatRTT observes agent heartbeat round-trip time.
	AgentHeartbeatRTT = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: namespace,
		Name:      "agent_heartbeat_rtt_seconds",
		Help:      "Observed agent heartbeat round-trip time in seconds.",
		Buckets:   []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1},
	}, []string{"user", "zone", "agent_id"})

	// UDPDropsTotal counts dropped UDP packets in server/agent queues.
	UDPDropsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: namespace,
		Name:      "udp_drops_total",
		Help:      "Total number of dropped UDP datagrams.",
	}, []string{"zone", "reason"})

	// WhitelistDenysTotal counts connections/datagrams rejected by IP whitelist.
	WhitelistDenysTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: namespace,
		Name:      "whitelist_denys_total",
		Help:      "Total number of connections or datagrams rejected by IP whitelist.",
	}, []string{"user", "zone", "port", "protocol"})

	// HTTPRequestsTotal counts management HTTP requests.
	HTTPRequestsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: namespace,
		Name:      "http_requests_total",
		Help:      "Total number of HTTP requests handled by the management server.",
	}, []string{"method", "path", "status"})

	// HTTPRequestDuration observes management HTTP request latencies.
	HTTPRequestDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: namespace,
		Name:      "http_request_duration_seconds",
		Help:      "Latency of management HTTP requests in seconds.",
		Buckets:   prometheus.DefBuckets,
	}, []string{"method", "path"})
)

// Handler returns the Prometheus HTTP metrics handler.
func Handler() http.Handler {
	return promhttp.Handler()
}

// GinMiddleware records HTTP request count and duration using normalized route paths.
func GinMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		path := c.FullPath()
		if path == "" || path == "/api/*any" {
			path = normalizeUnmatchedPath(c.Request.URL.Path)
		}
		if path == "/metrics" || path == "/healthz" || path == "/readyz" {
			c.Next()
			return
		}
		start := time.Now()
		c.Next()
		status := strconv.Itoa(c.Writer.Status())
		HTTPRequestsTotal.WithLabelValues(c.Request.Method, path, status).Inc()
		HTTPRequestDuration.WithLabelValues(c.Request.Method, path).Observe(time.Since(start).Seconds())
	}
}

func normalizeUnmatchedPath(p string) string {
	switch p {
	case "/api/v1/whoami",
		"/api/v1/system/info",
		"/api/v1/summary",
		"/api/v1/agent/list",
		"/api/v1/zone/list",
		"/api/v1/proxy/list",
		"/api/v1/proxy/port/check",
		"/api/v1/proxy/add",
		"/api/v1/proxy/update",
		"/api/v1/proxy/delete",
		"/api/v1/proxy/toggle",
		"/api/v1/proxy/remark",
		"/api/v1/proxy/p2p",
		"/api/v1/proxy/p2p/dial",
		"/api/v1/proxy/compress",
		"/api/v1/proxy/ratelimit",
		"/api/v1/proxy/listenip",
		"/api/v1/proxy/probe",
		"/api/v1/proxy/whitelist/temp",
		"/api/v1/audit/list",
		"/api/v1/connection/list",
		"/api/v1/connection/kill",
		"/api/v1/whitelist/denys",
		"/api/v1/support/ip",
		"/favicon.ico":
		return p
	}
	switch {
	case len(p) >= 5 && p[:5] == "/api/":
		return "/api/*"
	case len(p) >= 8 && p[:8] == "/static/":
		return "/static/*"
	case len(p) >= 8 && p[:8] == "/assets/":
		return "/assets/*"
	default:
		return p
	}
}
