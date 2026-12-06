package tuigateway

import (
	"path/filepath"
	"testing"
)

func TestOracleTUIPlugins(t *testing.T) {
	replayOracleTUISuite(t, "tui_plugins", func(t *testing.T, env oracleTUIEnv) {
		// Official load_catalog reads the checkout's plugin-catalog/; Go's
		// LoadCatalog reads HERMES_PLUGIN_CATALOG (same YAML files).
		t.Setenv("HERMES_PLUGIN_CATALOG", mustPluginCatalog(t))
	})
}

func mustPluginCatalog(t *testing.T) string {
	t.Helper()
	for _, c := range []string{
		filepath.Join("..", "..", "..", "src-hermes", "plugin-catalog"),
		"/workspace/hermes-go-engineer/src-hermes/plugin-catalog",
	} {
		abs, err := filepath.Abs(c)
		if err != nil {
			continue
		}
		if matches, _ := filepath.Glob(filepath.Join(abs, "google-meet.yaml")); len(matches) == 1 {
			return abs
		}
	}
	t.Fatal("plugin-catalog with google-meet.yaml not found")
	return ""
}
