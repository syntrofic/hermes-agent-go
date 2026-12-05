package plugins

import (
	"testing"
)

func TestGrantedCapabilitiesFromEntry(t *testing.T) {
	if len(GrantedCapabilities(nil)) != 0 {
		t.Fatal("nil")
	}
	entry := map[string]any{
		GrantedCapabilitiesKey: []any{"tools.override", "unknown.x", "tools.override", 1},
	}
	got := GrantedCapabilities(entry)
	if len(got) != 1 || got[0] != "tools.override" {
		t.Fatalf("%v", got)
	}
}

func TestPluginCapabilityGrantedLegacyAndList(t *testing.T) {
	if PluginCapabilityGranted(nil, "tools.override") {
		t.Fatal("nil deny")
	}
	if PluginCapabilityGranted(map[string]any{}, "nope") {
		t.Fatal("unknown")
	}
	entry := map[string]any{
		GrantedCapabilitiesKey: []any{"llm.side_question"},
	}
	if !PluginCapabilityGranted(entry, "llm.side_question") {
		t.Fatal("granted list")
	}
	// consent-only has no legacy path
	if PluginCapabilityGranted(map[string]any{}, "llm.side_question") {
		t.Fatal("ungranted consent-only")
	}
	legacy := map[string]any{"allow_tool_override": true}
	if !PluginCapabilityGranted(legacy, "tools.override") {
		t.Fatal("legacy flat")
	}
	nested := map[string]any{"llm": map[string]any{"allow_model_override": true}}
	if !PluginCapabilityGranted(nested, "llm.model_override") {
		t.Fatal("legacy nested")
	}
}

func TestPendingCapabilitiesAndDeclaredSetChanged(t *testing.T) {
	declared := []string{"tools.override", "llm.model_override", "unknown.x"}
	entry := map[string]any{
		GrantedCapabilitiesKey: []any{"tools.override"},
	}
	pending := PendingCapabilities(entry, declared)
	if len(pending) != 1 || pending[0] != "llm.model_override" {
		t.Fatalf("%v", pending)
	}
	if !DeclaredSetChanged(entry, declared) {
		t.Fatal("no consent hash → changed")
	}
	hash := CapabilitySetHash([]string{"tools.override", "llm.model_override"})
	entry[CapabilitiesConsentKey] = map[string]any{"hash": hash}
	if DeclaredSetChanged(entry, declared) {
		t.Fatal("matching hash → unchanged")
	}
	if !DeclaredSetChanged(entry, []string{"tools.override"}) {
		t.Fatal("narrower declared → changed")
	}
}

func TestCapabilityLegacyPath(t *testing.T) {
	p := CapabilityLegacyPath("llm.model_override")
	if len(p) != 2 || p[0] != "llm" || p[1] != "allow_model_override" {
		t.Fatalf("%v", p)
	}
	if CapabilityLegacyPath("llm.side_question") != nil && len(CapabilityLegacyPath("llm.side_question")) != 0 {
		t.Fatalf("%v", CapabilityLegacyPath("llm.side_question"))
	}
}
