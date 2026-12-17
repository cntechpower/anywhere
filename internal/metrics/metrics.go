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

	// AgentMuxSessions tracks active yamux sessions per agent on the server.
	AgentMuxSessions = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: namespace,
		Name:      "agent_mux_sessions",
		Help:      "Current number of active yamux sessions per agent.",
	}, []string{"user", "zone", "agent_id"})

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
		if path == "" {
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
	switch {
	case len(p) >= 5 && p[:5] == "/api/":
		return "/api/*"
	case len(p) >= 8 && p[:8] == "/static/":
		return "/static/*"
	case len(p) >= 8 && p[:8] == "/assets/":
		return "/assets/*"
	case p == "/favicon.ico":
		return "/favicon.ico"
	default:
		return p
	}
}
