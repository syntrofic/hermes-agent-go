package plugins_test

import (
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestLoadCatalogPlatformErrorFromFixture(t *testing.T) {
	dir := t.TempDir()
	body := "name: testonly-maconly\n" +
		"repo: https://example.invalid/TESTONLY/testonly-maconly.git\n" +
		"sha: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n" +
		"description: \"mac only\"\n" +
		"maintainer: TESTONLY\n" +
		"tier: community\n" +
		"category: tools\n" +
		"platforms:\n" +
		"  - macos\n" +
		"capabilities:\n" +
		"  provides_tools: []\n" +
		"  provides_hooks: []\n" +
		"  provides_middleware: []\n" +
		"  requires_env: []\n"
	writeCatalogEntry(t, dir, "testonly-maconly.yaml", body)
	t.Setenv("HERMES_PLUGIN_CATALOG", dir)
	got := plugins.LoadCatalog()
	if len(got) != 1 {
		t.Fatalf("%#v", got)
	}
	// Force linux host for deterministic typography without probing hardware.
	plugins.SetTestCatalogOSFamily(func() string { return "linux" })
	t.Cleanup(func() { plugins.SetTestCatalogOSFamily(nil) })
	want := "Plugin 'testonly-maconly' is unavailable on linux; supported platforms: macos."
	if err := plugins.CatalogPlatformError(got[0]); err != want {
		t.Fatalf("got %q want %q", err, want)
	}
	// Available when host matches alias.
	plugins.SetTestCatalogOSFamily(func() string { return "darwin" })
	if err := plugins.CatalogPlatformError(got[0]); err != "" {
		t.Fatalf("darwin should pass: %q", err)
	}
}
