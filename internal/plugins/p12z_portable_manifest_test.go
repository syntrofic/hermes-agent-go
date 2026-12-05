package plugins_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestPortableUnknownTopLevelWarns(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "unk")
	_ = os.MkdirAll(dir, 0o755)
	plugin := map[string]any{
		"$schema": pluginSchema,
		"name":    "example-plugin",
		"extra":   true,
		"extensions": map[string]any{
			"com.nousresearch.hermes": map[string]any{},
		},
	}
	pb, _ := json.Marshal(plugin)
	_ = os.WriteFile(filepath.Join(dir, "plugin.json"), pb, 0o644)
	rep := plugins.ValidatePluginDir(dir)
	want := "manifest: ignored unknown top-level field: extra"
	found := false
	for _, w := range rep.Warnings {
		if w == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("want %q in %v; out=%s", want, rep.Warnings, plugins.FormatValidate(rep))
	}
	if !rep.OK() {
		t.Fatalf("unknown field is nonfatal: %s", plugins.FormatValidate(rep))
	}
}

func TestPortableBadNameFails(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "badname")
	_ = os.MkdirAll(dir, 0o755)
	plugin := map[string]any{"$schema": pluginSchema, "name": "Not Valid"}
	pb, _ := json.Marshal(plugin)
	_ = os.WriteFile(filepath.Join(dir, "plugin.json"), pb, 0o644)
	rep := plugins.ValidatePluginDir(dir)
	out := plugins.FormatValidate(rep)
	if rep.OK() || !strings.Contains(out, "name does not satisfy v1 constraints") {
		t.Fatalf("want name fail, OK=%v out=%q", rep.OK(), out)
	}
}

func TestPortableFutureServerKeyTypography(t *testing.T) {
	dir := writePortableMCP(t, "future-key", map[string]any{
		"trade": map[string]any{"type": "stdio", "command": "python"},
	}, map[string]any{
		"trade": map[string]any{"trust": "untrusted", "future_key": 5},
	})
	rep := plugins.ValidatePluginDir(dir)
	want := "server:trade: ignored unknown keys ['future_key'] (needs a newer Hermes)"
	found := false
	for _, w := range rep.Warnings {
		if w == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("want %q in %v", want, rep.Warnings)
	}
}
