package tracing

import (
	"context"
	"testing"
)

func TestNewParseAndContext(t *testing.T) {
	tc, err := New(true)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	raw := tc.String()
	parsed, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse(%q): %v", raw, err)
	}
	if parsed != tc {
		t.Fatalf("got %+v, want %+v", parsed, tc)
	}

	ctx := WithContext(context.Background(), parsed)
	got, ok := FromContext(ctx)
	if !ok || got != parsed {
		t.Fatalf("FromContext = (%+v, %v), want (%+v, true)", got, ok, parsed)
	}
}

func TestParseInvalid(t *testing.T) {
	cases := []string{
		"",
		"01-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
		"00-00000000000000000000000000000000-00f067aa0ba902b7-01",
		"00-short-00f067aa0ba902b7-01",
	}
	for _, c := range cases {
		if _, err := Parse(c); err == nil {
			t.Fatalf("expected error for %q", c)
		}
	}
}
