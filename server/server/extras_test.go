package server

import "testing"

func TestWhitelistCIDRHelpers(t *testing.T) {
	if got := normalizeWhitelistCIDR("203.0.113.10"); got != "203.0.113.10/32" {
		t.Fatalf("expected /32, got %q", got)
	}
	if got := normalizeWhitelistCIDR("10.0.0.0/8"); got != "10.0.0.0/8" {
		t.Fatalf("expected CIDR unchanged, got %q", got)
	}
	if got := normalizeWhitelistCIDR("not-an-ip"); got != "" {
		t.Fatalf("expected empty for invalid input, got %q", got)
	}
	added := addCIDRToList("127.0.0.1/32", "203.0.113.10/32")
	if added != "127.0.0.1/32,203.0.113.10/32" {
		t.Fatalf("unexpected add result: %q", added)
	}
	dup := addCIDRToList(added, "203.0.113.10/32")
	if dup != added {
		t.Fatalf("expected idempotent add, got %q", dup)
	}
	removed := removeCIDRFromList(added, "203.0.113.10/32")
	if removed != "127.0.0.1/32" {
		t.Fatalf("unexpected remove result: %q", removed)
	}
}

func TestHostOnly(t *testing.T) {
	if got := hostOnly("App.Example.COM:8080"); got != "app.example.com" {
		t.Fatalf("unexpected hostOnly: %q", got)
	}
	if got := hostOnly("app.example.com"); got != "app.example.com" {
		t.Fatalf("unexpected hostOnly: %q", got)
	}
}
