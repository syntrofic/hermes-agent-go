package plugins_test

import (
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestLoadCatalogTitlesAndSHAShort(t *testing.T) {
	dir := t.TempDir()
	body := "name: testonly-titled\n" +
		"repo: https://example.invalid/TESTONLY/testonly-titled.git\n" +
		"sha: abcdef0123456789abcdef0123456789abcdef01\n" +
		"description: \"titled\"\n" +
		"maintainer: TESTONLY\n" +
		"tier: community\n" +
		"category: tools\n" +
		"title: \"TESTONLY Display\"\n" +
		"capabilities:\n" +
		"  provides_tools: []\n" +
		"  provides_hooks: []\n" +
		"  provides_middleware: []\n" +
		"  requires_env: []\n"
	writeCatalogEntry(t, dir, "testonly-titled.yaml", body)
	t.Setenv("HERMES_PLUGIN_CATALOG", dir)
	got := plugins.LoadCatalog()
	if len(got) != 1 {
		t.Fatalf("%#v", got)
	}
	titles := plugins.CatalogTitles(got)
	if titles["testonly-titled"] != "TESTONLY Display" {
		t.Fatalf("%#v", titles)
	}
	if plugins.CatalogSHAShort(got[0].SHA) != "abcdef0" {
		t.Fatal(plugins.CatalogSHAShort(got[0].SHA))
	}
	sidecar := map[string]any{"sha": got[0].SHA, "pin": ""}
	if !plugins.AtCatalogPin(sidecar, got[0].SHA) {
		t.Fatal("at pin")
	}
	if plugins.CatalogUpdateAvailable(got[0].SHA, sidecar, got[0].SHA) {
		t.Fatal("no update when at pin")
	}
}
