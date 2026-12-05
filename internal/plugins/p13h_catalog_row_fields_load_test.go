package plugins_test

import (
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestCatalogRowFieldsFromFixtureCatalog(t *testing.T) {
	dir := t.TempDir()
	sha := "abcdef0123456789abcdef0123456789abcdef01"
	body := "name: testonly-row\n" +
		"repo: https://example.invalid/TESTONLY/testonly-row.git\n" +
		"sha: " + sha + "\n" +
		"description: \"row\"\n" +
		"maintainer: TESTONLY\n" +
		"tier: verified\n" +
		"category: tools\n" +
		"version: \"9.9.9\"\n" +
		"capabilities:\n" +
		"  provides_tools: []\n" +
		"  provides_hooks: []\n" +
		"  provides_middleware: []\n" +
		"  requires_env: []\n"
	writeCatalogEntry(t, dir, "testonly-row.yaml", body)
	t.Setenv("HERMES_PLUGIN_CATALOG", dir)
	entries := plugins.LoadCatalog()
	pins, vers, _ := plugins.CatalogRowsMaps(entries)
	// Simulate install at pin.
	sidecar := plugins.CatalogInstallRecordFromBlock(map[string]any{
		"name": "testonly-row", "tier": "verified", "sha": sha, "pin": sha,
	})
	row := plugins.CatalogRowFields(sidecar, pins, vers)
	if row["catalog_name"] != "testonly-row" || row["catalog_tier"] != "verified" {
		t.Fatalf("%#v", row)
	}
	if row["catalog_sha"] != sha || row["catalog_version"] != "9.9.9" || row["update_available"] != false {
		t.Fatalf("%#v", row)
	}
	// Off-pin install.
	sidecar["sha"] = "dddddddddddddddddddddddddddddddddddddddd"
	sidecar["pin"] = sidecar["sha"]
	row = plugins.CatalogRowFields(sidecar, pins, vers)
	if row["update_available"] != true {
		t.Fatalf("want update: %#v", row)
	}
}
