package metrics

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestGinMiddlewareAndHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(GinMiddleware())
	r.GET("/api/v1/whoami", func(c *gin.Context) {
		c.String(http.StatusOK, "ok")
	})
	r.GET("/metrics", gin.WrapH(Handler()))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/whoami", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	mreq := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	mw := httptest.NewRecorder()
	r.ServeHTTP(mw, mreq)
	if mw.Code != http.StatusOK {
		t.Fatalf("expected 200 from /metrics, got %d", mw.Code)
	}
	body := mw.Body.String()
	if !strings.Contains(body, `anywhere_http_requests_total{method="GET",path="/api/v1/whoami",status="200"}`) {
		t.Fatalf("expected http metric in /metrics output, got:\n%s", body)
	}
}

func TestAPIWildcardPathNormalization(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(GinMiddleware())
	apiGroup := r.Group("/api")
	apiGroup.Any("/*any", func(c *gin.Context) {
		c.String(http.StatusOK, "ok")
	})
	r.GET("/metrics", gin.WrapH(Handler()))

	for _, p := range []string{"/api/v1/proxy/list", "/api/v1/unknown/12345"} {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
	}

	mw := httptest.NewRecorder()
	r.ServeHTTP(mw, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := mw.Body.String()
	if !strings.Contains(body, `path="/api/v1/proxy/list"`) {
		t.Fatalf("expected /api/v1/proxy/list label, got:\n%s", body)
	}
	if !strings.Contains(body, `path="/api/*"`) {
		t.Fatalf("expected unknown /api/ path to normalize to /api/*, got:\n%s", body)
	}
}
