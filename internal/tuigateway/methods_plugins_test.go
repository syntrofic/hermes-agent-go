package tuigateway

import (
	"path/filepath"
	"testing"
)

func TestOracleTUIPlugins(t *testing.T) {
	// Catalog lookup in this suite uses only google-meet. Keep the exact
	// v0.23.6 manifest with the fixture, independent of sibling checkouts.
	abs, err := filepath.Abs(filepath.Join("testdata", "plugin-catalog"))
	if err != nil {
		t.Fatal(err)
	}
	replayOracleTUISuite(t, "tui_plugins", func(t *testing.T, env oracleTUIEnv) {
		t.Setenv("HERMES_PLUGIN_CATALOG", abs)
	})
}
