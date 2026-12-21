// Package tracing implements lightweight, zero-dependency W3C Trace Context
// (traceparent) generation, parsing, and context propagation so Anywhere can
// interoperate with OpenTelemetry collectors without bloating binaries with a
// full OTLP SDK.
package tracing

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
)

const (
	// HeaderTraceParent is the standard W3C Trace Context HTTP header.
	HeaderTraceParent = "traceparent"
	version00         = "00"
)

// TraceContext represents a parsed W3C traceparent value.
type TraceContext struct {
	TraceID string
	SpanID  string
	Sampled bool
}

// String formats the TraceContext as a valid W3C traceparent string.
func (tc TraceContext) String() string {
	flags := "00"
	if tc.Sampled {
		flags = "01"
	}
	return fmt.Sprintf("%s-%s-%s-%s", version00, tc.TraceID, tc.SpanID, flags)
}

// New generates a new random TraceContext.
func New(sampled bool) (TraceContext, error) {
	var traceID [16]byte
	var spanID [8]byte
	if _, err := rand.Read(traceID[:]); err != nil {
		return TraceContext{}, fmt.Errorf("generate trace id: %w", err)
	}
	if _, err := rand.Read(spanID[:]); err != nil {
		return TraceContext{}, fmt.Errorf("generate span id: %w", err)
	}
	return TraceContext{
		TraceID: hex.EncodeToString(traceID[:]),
		SpanID:  hex.EncodeToString(spanID[:]),
		Sampled: sampled,
	}, nil
}

// Parse parses a W3C traceparent header string (version 00).
func Parse(raw string) (TraceContext, error) {
	parts := strings.Split(strings.TrimSpace(raw), "-")
	if len(parts) != 4 || parts[0] != version00 {
		return TraceContext{}, fmt.Errorf("invalid traceparent format")
	}
	traceID, spanID, flags := parts[1], parts[2], parts[3]
	if len(traceID) != 32 || len(spanID) != 16 || len(flags) != 2 {
		return TraceContext{}, fmt.Errorf("invalid traceparent field length")
	}
	if _, err := hex.DecodeString(traceID); err != nil {
		return TraceContext{}, fmt.Errorf("invalid trace id hex: %w", err)
	}
	if _, err := hex.DecodeString(spanID); err != nil {
		return TraceContext{}, fmt.Errorf("invalid span id hex: %w", err)
	}
	fb, err := hex.DecodeString(flags)
	if err != nil {
		return TraceContext{}, fmt.Errorf("invalid trace flags: %w", err)
	}
	if traceID == strings.Repeat("0", 32) || spanID == strings.Repeat("0", 16) {
		return TraceContext{}, fmt.Errorf("zero trace/span id not allowed")
	}
	return TraceContext{
		TraceID: strings.ToLower(traceID),
		SpanID:  strings.ToLower(spanID),
		Sampled: fb[0]&1 == 1,
	}, nil
}

type ctxKey struct{}

// WithContext stores tc in ctx.
func WithContext(ctx context.Context, tc TraceContext) context.Context {
	return context.WithValue(ctx, ctxKey{}, tc)
}

// FromContext extracts a TraceContext from ctx if present.
func FromContext(ctx context.Context) (TraceContext, bool) {
	if ctx == nil {
		return TraceContext{}, false
	}
	tc, ok := ctx.Value(ctxKey{}).(TraceContext)
	return tc, ok
}
