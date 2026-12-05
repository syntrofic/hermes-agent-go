package plugins_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestSelectionActivationNoConfigWrite(t *testing.T) {
	enabled := map[string]struct{}{}
	disabled := map[string]struct{}{"TESTONLY/plug": {}, "plug": {}}
	aliases := plugins.PluginAliases("TESTONLY/plug", "testonly-plug")
	plugins.ApplyActivation(enabled, disabled, "TESTONLY/plug", aliases, true)
	if _, ok := enabled["TESTONLY/plug"]; !ok {
		t.Fatal("enabled")
	}
	// In-memory only — no config.yaml touch.
	root := t.TempDir()
	dir := filepath.Join(root, "plugins", "TESTONLY")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "__init__.py"), []byte("# TESTONLY\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !plugins.LooksLikePluginDir(dir) {
		t.Fatal("init")
	}
	got, err := plugins.ResolveSubdirWithin(root, "plugins/TESTONLY")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Clean(got) != filepath.Clean(dir) {
		t.Fatalf("%q vs %q", got, dir)
	}
}
