package slash

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestBindPluginRowsIntoDispatch(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "plugins")
	dir := filepath.Join(root, "testonly-slash")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte("name: testonly-slash\nversion: \"3.0\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	entries := plugins.DiscoverUser(home)
	env := &Env{CLI: true, HomeDisplay: "~/.hermes-fixture"}
	env.BindPluginRows(entries, map[string]struct{}{"testonly-slash": {}}, nil, nil, root, map[string]plugins.LoadedPluginInfo{
		"testonly-slash": {Commands: 4},
	})
	if env.BundledPluginCount != 0 || len(env.PluginRows) != 1 {
		t.Fatalf("%+v %d", env.PluginRows, env.BundledPluginCount)
	}
	got := Dispatch("/plugins", env)
	if !strings.Contains(got.Output, "User plugins (1):") {
		t.Fatalf("%q", got.Output)
	}
	if !strings.Contains(got.Output, "✓ testonly-slash v3.0") || !strings.Contains(got.Output, "(4 commands)") {
		t.Fatalf("%q", got.Output)
	}
}
