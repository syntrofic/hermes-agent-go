package plugins

import (
	"strings"
	"testing"
)

func TestConfigKeyPathParity(t *testing.T) {
	cases := map[any]string{
		"memory.mem0": "memory.mem0",
		"agent":       "",
		"a.b.c":       "a.b.c",
		"":            "",
		"  x.y  ":     "x.y",
		"a.":          "",
		".b":          "",
		"a..b":        "",
		1:             "",
		nil:           "",
	}
	for in, want := range cases {
		if got := ConfigKeyPath(in); got != want {
			t.Fatalf("%v: got %q want %q", in, got, want)
		}
	}
}

func TestManifestConfigKeysSkipsBad(t *testing.T) {
	got := ManifestConfigKeys(map[string]any{
		"config_keys": []any{"memory.mem0", "agent", "a.b.c", 3, "bad.", "ok.path"},
	})
	want := []string{"memory.mem0", "a.b.c", "ok.path"}
	if len(got) != len(want) {
		t.Fatalf("%v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%v", got)
		}
	}
}

func TestValidateConfigSchemaSettingsTypography(t *testing.T) {
	schema := map[string]any{
		"name":   map[string]any{"type": "str", "required": true},
		"count":  map[string]any{"type": "int"},
		"flag":   map[string]any{"type": "bool"},
		"ratio":  map[string]any{"type": "float"},
		"secret": map[string]any{"type": "secret"},
		"opt":    map[string]any{"type": "str", "required": true, "default": "x"},
	}
	settings := map[string]any{
		"count":  true,
		"flag":   1,
		"ratio":  "no",
		"secret": 3,
	}
	got := ValidateConfigSchemaSettings("demo", schema, settings)
	joined := strings.Join(got, "\n")
	for _, want := range []string{
		"plugins.entries.demo.settings.name is required by the plugin's config_schema but is not set",
		"plugins.entries.demo.settings.count should be int (got bool)",
		"plugins.entries.demo.settings.flag should be bool (got int)",
		"plugins.entries.demo.settings.ratio should be float (got str)",
		"plugins.entries.demo.settings.secret should be secret (got int)",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "settings.opt") {
		t.Fatal("required+default must not warn when absent")
	}
}

func TestResolvePluginLoadOrderDepsAndCycle(t *testing.T) {
	ordered := ResolvePluginLoadOrder([]LoadOrderEntry{
		{Key: "b", Name: "Bee"},
		{Key: "a", Name: "Aye", RequiresPlugins: []PluginDep{{ID: "b"}}},
		{Key: "c", Name: "Cee", RequiresPlugins: []PluginDep{{ID: "Aye"}}},
	})
	want := []string{"b", "a", "c"}
	if len(ordered) != 3 || ordered[0] != want[0] || ordered[1] != want[1] || ordered[2] != want[2] {
		t.Fatalf("%v", ordered)
	}
	cycle := ResolvePluginLoadOrder([]LoadOrderEntry{
		{Key: "a", Name: "A", RequiresPlugins: []PluginDep{{ID: "b"}}},
		{Key: "b", Name: "B", RequiresPlugins: []PluginDep{{ID: "a"}}},
	})
	if len(cycle) != 2 || cycle[0] != "a" || cycle[1] != "b" {
		t.Fatalf("cycle fallback %v", cycle)
	}
}

func TestParsePluginDep(t *testing.T) {
	d, ok := ParsePluginDep("foo")
	if !ok || d.ID != "foo" || d.VersionRange != "" {
		t.Fatalf("%v %v", d, ok)
	}
	d, ok = ParsePluginDep(map[string]any{"id": "bar", "version_range": ">=1"})
	if !ok || d.ID != "bar" || d.VersionRange != ">=1" {
		t.Fatalf("%v %v", d, ok)
	}
	if _, ok := ParsePluginDep(map[string]any{"id": ""}); ok {
		t.Fatal("empty id")
	}
}
