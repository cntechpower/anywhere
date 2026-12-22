package log

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestStructuredJSONLogging(t *testing.T) {
	var buf bytes.Buffer
	if err := InitWithWriter(&buf, "info", "json"); err != nil {
		t.Fatalf("InitWithWriter: %v", err)
	}
	defer func() { _ = Init("info", "text") }()

	h := NewHeader("zone").With("zone", "asia", "port", 8080)
	h.Info("proxy added", "protocol", "tcp", "local_addr", "127.0.0.1:80")

	var entry map[string]any
	if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
		t.Fatalf("unmarshal json log %q: %v", buf.String(), err)
	}
	if entry["component"] != "zone" {
		t.Fatalf("expected component=zone, got %v", entry["component"])
	}
	if entry["zone"] != "asia" {
		t.Fatalf("expected zone=asia, got %v", entry["zone"])
	}
	if entry["port"] != float64(8080) {
		t.Fatalf("expected port=8080, got %v", entry["port"])
	}
	if entry["protocol"] != "tcp" {
		t.Fatalf("expected protocol=tcp, got %v", entry["protocol"])
	}
	if entry["msg"] != "proxy added" {
		t.Fatalf("expected msg='proxy added', got %v", entry["msg"])
	}
}
