package plugins_test

import (
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestParseDeclaredThenPendingFromManifestList(t *testing.T) {
	// Manifest capabilities list → parse → pending against fixture grants.
	raw := []any{"tools.override", "gateway.platform_actions", "bogus.cap"}
	declared := plugins.ParseDeclaredCapabilities(raw)
	if len(declared) != 2 {
		t.Fatalf("%v", declared)
	}
	entry := map[string]any{
		plugins.GrantedCapabilitiesKey: []any{"tools.override"},
		plugins.CapabilitiesConsentKey: map[string]any{
			"hash": plugins.CapabilitySetHash(declared),
		},
	}
	pending := plugins.PendingCapabilities(entry, declared)
	if len(pending) != 1 || pending[0] != "gateway.platform_actions" {
		t.Fatalf("%v", pending)
	}
	if plugins.DeclaredSetChanged(entry, declared) {
		t.Fatal("hash matches declared")
	}
	if !plugins.PluginCapabilityGranted(entry, "tools.override") {
		t.Fatal("granted")
	}
	if plugins.PluginCapabilityGranted(entry, "gateway.platform_actions") {
		t.Fatal("pending must not be granted")
	}
}
