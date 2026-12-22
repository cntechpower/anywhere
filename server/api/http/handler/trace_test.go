package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/cntechpower/anywhere/internal/log"
	"github.com/cntechpower/anywhere/internal/tracing"
)

func TestTracingAndAccessLogMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var buf bytes.Buffer
	if err := log.InitWithWriter(&buf, "info", "json"); err != nil {
		t.Fatalf("InitWithWriter: %v", err)
	}
	defer func() { _ = log.Init("info", "text") }()

	r := gin.New()
	r.Use(tracingAndAccessLogMiddleware())
	r.GET("/api/v1/whoami", func(c *gin.Context) {
		tc, ok := tracing.FromContext(c.Request.Context())
		if !ok || tc.TraceID == "" {
			t.Errorf("expected trace context in request")
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	t.Run("preserves valid traceparent", func(t *testing.T) {
		buf.Reset()
		in := "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
		req := httptest.NewRequest(http.MethodGet, "/api/v1/whoami", nil)
		req.Header.Set(tracing.HeaderTraceParent, in)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", w.Code)
		}
		if got := w.Header().Get(tracing.HeaderTraceParent); got != in {
			t.Fatalf("expected traceparent %q, got %q", in, got)
		}
		var entry map[string]any
		if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
			t.Fatalf("unmarshal log %q: %v", buf.String(), err)
		}
		if entry["trace_id"] != "4bf92f3577b34da6a3ce929d0e0e4736" {
			t.Fatalf("unexpected trace_id: %v", entry["trace_id"])
		}
		if entry["path"] != "/api/v1/whoami" || entry["method"] != "GET" {
			t.Fatalf("unexpected request fields: %v", entry)
		}
	})

	t.Run("generates traceparent when absent", func(t *testing.T) {
		buf.Reset()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/whoami", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		out := w.Header().Get(tracing.HeaderTraceParent)
		if _, err := tracing.Parse(out); err != nil {
			t.Fatalf("expected valid generated traceparent, got %q: %v", out, err)
		}
	})
}
