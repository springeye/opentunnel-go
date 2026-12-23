// Ported names tests from crates/opentunnel-server/src/relay.rs.
package relay

import "testing"

func TestNamesRoutes(t *testing.T) {
	domain := "opentunnel.xyz"
	id := "abcdefghijkl"
	if got, ok := TunnelID("api.abcdefghijkl.opentunnel.xyz", domain); !ok || got != id {
		t.Fatalf("TunnelID = %q %v", got, ok)
	}
	if got, ok := RouteName("abcdefghijkl.opentunnel.xyz", id, domain); !ok || got != "@" {
		t.Fatalf("RouteName root = %q %v", got, ok)
	}
	if got, ok := RouteName("api.abcdefghijkl.opentunnel.xyz", id, domain); !ok || got != "api" {
		t.Fatalf("RouteName api = %q %v", got, ok)
	}
	if got, ok := RouteName("a.b.abcdefghijkl.opentunnel.xyz", id, domain); ok {
		t.Fatalf("deep RouteName = %q, want rejected", got)
	}
	if got, ok := RouteName("xabcdefghijkl.opentunnel.xyz", id, domain); ok {
		t.Fatalf("prefix RouteName = %q, want rejected", got)
	}
	if _, ok := TunnelID("unrelated.example", domain); ok {
		t.Fatal("unrelated hostname accepted")
	}
	if _, ok := TunnelID("a.b.c.opentunnel.xyz", domain); ok {
		t.Fatal("too-deep hostname accepted")
	}
	if _, ok := TunnelID(".opentunnel.xyz", domain); ok {
		t.Fatal("empty ID accepted")
	}
}
