package log

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestInitJSONAndDynamicLevel(t *testing.T) {
	var buf bytes.Buffer
	if err := InitWithWriter(&buf, "warn", "json"); err != nil {
		t.Fatalf("InitWithWriter: %v", err)
	}
	t.Cleanup(func() {
		_ = Init("info", "text")
	})

	h := NewHeader("testcomp").With("zone", "z1")
	h.Infof("should be filtered")
	if buf.Len() != 0 {
		t.Fatalf("expected info log to be filtered at warn level, got %q", buf.String())
	}

	h.Warnf("warn message %d", 42)
	var rec map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &rec); err != nil {
		t.Fatalf("expected valid json log line, got %q: %v", buf.String(), err)
	}
	if rec["component"] != "testcomp" || rec["zone"] != "z1" || rec["msg"] != "warn message 42" {
		t.Fatalf("unexpected json fields: %+v", rec)
	}

	buf.Reset()
	if err := SetLevel("debug"); err != nil {
		t.Fatalf("SetLevel: %v", err)
	}
	h.Debugf("debug now visible")
	if !strings.Contains(buf.String(), "debug now visible") {
		t.Fatalf("expected debug log after SetLevel, got %q", buf.String())
	}
}

func TestInvalidLevel(t *testing.T) {
	if err := SetLevel("verbose"); err == nil {
		t.Fatal("expected error for invalid log level")
	}
}
