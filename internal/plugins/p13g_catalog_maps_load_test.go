package plugins_test

import (
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestLoadCatalogRowsMapsFromFixture(t *testing.T) {
	dir := t.TempDir()
	body := "name: testonly-maps\n" +
		"repo: https://example.invalid/TESTONLY/testonly-maps.git\n" +
		"sha: abcdef0123456789abcdef0123456789abcdef01\n" +
		"description: \"maps\"\n" +
		"maintainer: TESTONLY\n" +
		"tier: official\n" +
		"category: tools\n" +
		"version: \"3.1.0\"\n" +
		"title: \"Maps Title\"\n" +
		"capabilities:\n" +
		"  provides_tools: []\n" +
		"  provides_hooks: []\n" +
		"  provides_middleware: []\n" +
		"  requires_env: []\n"
	writeCatalogEntry(t, dir, "testonly-maps.yaml", body)
	t.Setenv("HERMES_PLUGIN_CATALOG", dir)
	entries := plugins.LoadCatalog()
	pins, vers, titles := plugins.CatalogRowsMaps(entries)
	if pins["testonly-maps"] != "abcdef0123456789abcdef0123456789abcdef01" {
		t.Fatalf("%#v", pins)
	}
	if vers["testonly-maps"] != "3.1.0" || titles["testonly-maps"] != "Maps Title" {
		t.Fatalf("%#v %#v", vers, titles)
	}
	// Provenance: official+pin from fixture block may register login backend.
	block := map[string]any{"name": "testonly-maps", "tier": "official", "pin": pins["testonly-maps"]}
	if err := plugins.LoginBackendProvenanceError("user", block, false, ""); err != "" {
		t.Fatalf("want pass: %q", err)
	}
	if !strings.Contains(plugins.PinLabel(entries[0]), "3.1.0 @ abcdef01") {
		t.Fatalf("%q", plugins.PinLabel(entries[0]))
	}
}
