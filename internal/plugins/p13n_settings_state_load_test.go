package plugins_test

import (
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestSettingsEntryFromFixtureConfig(t *testing.T) {
	cfg := map[string]any{
		"plugins": map[string]any{
			"entries": map[string]any{
				"TESTONLY-plug": map[string]any{
					"settings": map[string]any{"retry": map[string]any{"policy": "TESTONLY"}},
				},
			},
		},
	}
	entry := plugins.PluginSettingsEntry(cfg, "TESTONLY-plug")
	if entry == nil {
		t.Fatal("nil")
	}
	segs, err := plugins.PluginRelativeSegments("retry.policy")
	if err != nil {
		t.Fatal(err)
	}
	settings, _ := entry["settings"].(map[string]any)
	got := plugins.NestedPluginValue(settings, segs, nil)
	if got != "TESTONLY" {
		t.Fatalf("%v", got)
	}
	// Naming only — must not mkdir plugin-data.
	ns := plugins.PluginDataNamespaceName("TESTONLY-plug", "")
	if !stringsHasPrefix(ns, "agent-plugin-") {
		t.Fatalf("%q", ns)
	}
}

func stringsHasPrefix(s, p string) bool {
	return len(s) >= len(p) && s[:len(p)] == p
}
