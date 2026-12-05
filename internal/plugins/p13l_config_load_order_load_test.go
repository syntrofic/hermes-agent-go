package plugins_test

import (
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestLoadOrderFromParsedDeps(t *testing.T) {
	rawDeps := []any{
		"base",
		map[string]any{"id": "mid", "version_range": ">=0.1"},
	}
	var deps []plugins.PluginDep
	for _, item := range rawDeps {
		if d, ok := plugins.ParsePluginDep(item); ok {
			deps = append(deps, d)
		}
	}
	ordered := plugins.ResolvePluginLoadOrder([]plugins.LoadOrderEntry{
		{Key: "base", Name: "Base"},
		{Key: "mid", Name: "Mid", RequiresPlugins: []plugins.PluginDep{{ID: "base"}}},
		{Key: "top", Name: "Top", RequiresPlugins: deps},
	})
	if len(ordered) != 3 || ordered[0] != "base" || ordered[1] != "mid" || ordered[2] != "top" {
		t.Fatalf("%v", ordered)
	}
	keys := plugins.ManifestConfigKeys(map[string]any{
		"config_keys": []any{"plugins.entries", "x"},
	})
	if len(keys) != 1 || keys[0] != "plugins.entries" {
		t.Fatalf("%v", keys)
	}
}
