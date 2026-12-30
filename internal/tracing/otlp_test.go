package tracing

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestOTLPExporterSendsValidPayload(t *testing.T) {
	var gotPath string
	var gotBody map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	if NewOTLPExporter("", "anywhered") != nil {
		t.Fatal("expected nil exporter when endpoint is empty")
	}
	exp := NewOTLPExporter(srv.URL, "anywhered")
	now := time.Now()
	if err := exp.Export(context.Background(), []SpanRecord{{
		TraceID:   "0123456789abcdef0123456789abcdef",
		SpanID:    "0123456789abcdef",
		Name:      "GET /api/v1/proxy/list",
		StartTime: now.Add(-5 * time.Millisecond),
		EndTime:   now,
		StatusOK:  true,
	}}); err != nil {
		t.Fatalf("export failed: %v", err)
	}
	if gotPath != "/v1/traces" {
		t.Fatalf("expected /v1/traces, got %q", gotPath)
	}
	if _, ok := gotBody["resourceSpans"]; !ok {
		t.Fatalf("missing resourceSpans in payload: %v", gotBody)
	}
}
