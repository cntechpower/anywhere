package tracing

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// SpanRecord holds a minimal span payload compatible with OTLP/HTTP JSON (v1/traces).
type SpanRecord struct {
	TraceID   string
	SpanID    string
	Name      string
	StartTime time.Time
	EndTime   time.Time
	StatusOK  bool
}

// OTLPExporter sends span batches to an OTLP/HTTP JSON endpoint (e.g.
// http://127.0.0.1:4318/v1/traces) using only the Go standard library.
type OTLPExporter struct {
	endpoint    string
	serviceName string
	client      *http.Client
}

// NewOTLPExporter creates an exporter targeting endpoint. If endpoint is empty,
// nil is returned (export disabled).
func NewOTLPExporter(endpoint, serviceName string) *OTLPExporter {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return nil
	}
	if !strings.HasSuffix(endpoint, "/v1/traces") {
		endpoint = strings.TrimRight(endpoint, "/") + "/v1/traces"
	}
	if serviceName == "" {
		serviceName = "anywhered"
	}
	return &OTLPExporter{
		endpoint:    endpoint,
		serviceName: serviceName,
		client:      &http.Client{Timeout: 5 * time.Second},
	}
}

// Export sends spans as a single OTLP/HTTP JSON resourceSpans payload.
func (e *OTLPExporter) Export(ctx context.Context, spans []SpanRecord) error {
	if e == nil || len(spans) == 0 {
		return nil
	}
	otlpSpans := make([]map[string]interface{}, 0, len(spans))
	for _, s := range spans {
		code := 1 // STATUS_CODE_OK
		if !s.StatusOK {
			code = 2 // STATUS_CODE_ERROR
		}
		otlpSpans = append(otlpSpans, map[string]interface{}{
			"traceId":           s.TraceID,
			"spanId":            s.SpanID,
			"name":              s.Name,
			"kind":              2, // SPAN_KIND_SERVER
			"startTimeUnixNano": strconv.FormatInt(s.StartTime.UnixNano(), 10),
			"endTimeUnixNano":   strconv.FormatInt(s.EndTime.UnixNano(), 10),
			"status":            map[string]interface{}{"code": code},
		})
	}
	payload := map[string]interface{}{
		"resourceSpans": []map[string]interface{}{
			{
				"resource": map[string]interface{}{
					"attributes": []map[string]interface{}{
						{"key": "service.name", "value": map[string]string{"stringValue": e.serviceName}},
					},
				},
				"scopeSpans": []map[string]interface{}{
					{
						"scope": map[string]string{"name": "anywhere/tracing"},
						"spans": otlpSpans,
					},
				},
			},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal otlp payload: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build otlp request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.client.Do(req)
	if err != nil {
		return fmt.Errorf("post otlp traces: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("otlp collector returned status %d", resp.StatusCode)
	}
	return nil
}
