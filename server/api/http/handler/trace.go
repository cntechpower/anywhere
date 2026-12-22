package handler

import (
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/cntechpower/anywhere/internal/log"
	"github.com/cntechpower/anywhere/internal/tracing"
)

// tracingAndAccessLogMiddleware extracts or creates a W3C traceparent context,
// echoes it on the response header, and emits a structured access log entry
// with trace_id for API/console requests.
func tracingAndAccessLogMiddleware() gin.HandlerFunc {
	h := log.NewHeader("http")
	return func(c *gin.Context) {
		raw := c.GetHeader(tracing.HeaderTraceParent)
		tc, err := tracing.Parse(raw)
		if err != nil {
			tc, err = tracing.New(true)
			if err != nil {
				c.Next()
				return
			}
		}
		c.Request = c.Request.WithContext(tracing.WithContext(c.Request.Context(), tc))
		c.Header(tracing.HeaderTraceParent, tc.String())

		path := c.Request.URL.Path
		skipLog := path == "/healthz" || path == "/readyz" || path == "/metrics" ||
			strings.HasPrefix(path, "/assets/") || strings.HasPrefix(path, "/static/")

		start := time.Now()
		c.Next()

		if skipLog {
			return
		}
		status := c.Writer.Status()
		latencyMs := float64(time.Since(start).Microseconds()) / 1000.0
		args := []any{
			"method", c.Request.Method,
			"path", path,
			"status", status,
			"latency_ms", latencyMs,
			"client_ip", c.ClientIP(),
			"trace_id", tc.TraceID,
		}
		if len(c.Errors) > 0 {
			args = append(args, "error", c.Errors.String())
		}
		if status >= 500 {
			h.Error("http request", args...)
		} else if status >= 400 {
			h.Warn("http request", args...)
		} else {
			h.Info("http request", args...)
		}
	}
}
