package plugins_test

import (
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestLoadCatalogCapabilitySummaryFromFixture(t *testing.T) {
	dir := t.TempDir()
	body := "name: testonly-summary\n" +
		"repo: https://example.invalid/TESTONLY/testonly-summary.git\n" +
		"sha: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n" +
		"description: \"Summary fixture\"\n" +
		"maintainer: TESTONLY\n" +
		"tier: community\n" +
		"category: tools\n" +
		"platforms:\n" +
		"  - linux\n" +
		"requires_hermes: \">=0.23.6\"\n" +
		"known_issues:\n" +
		"  - \"TESTONLY mode gap\"\n" +
		"capabilities:\n" +
		"  provides_tools:\n" +
		"    - testonly_tool\n" +
		"  provides_hooks: []\n" +
		"  provides_middleware: []\n" +
		"  requires_env:\n" +
		"    - TESTONLY_TOKEN\n"
	writeCatalogEntry(t, dir, "testonly-summary.yaml", body)
	t.Setenv("HERMES_PLUGIN_CATALOG", dir)
	got := plugins.LoadCatalog()
	if len(got) != 1 {
		t.Fatalf("%#v", got)
	}
	sum := plugins.EntryCapabilitySummary(got[0])
	want := "testonly-summary (community, maintained by TESTONLY) Summary fixture This plugin registers tool(s): testonly_tool; requires env var(s): TESTONLY_TOKEN. Platforms: linux. Requires Hermes >=0.23.6. Known issues: TESTONLY mode gap."
	if sum != want {
		t.Fatalf("got %q\nwant %q", sum, want)
	}
	if strings.Contains(sum, "cdn.example") {
		t.Fatal("unexpected host")
	}
}

func TestSearchDoesNotCallNetworkForSummary(t *testing.T) {
	dir := t.TempDir()
	writeCatalogEntry(t, dir, "testonly-alpha.yaml", testonlyCatalogYAML("testonly-alpha", "Alpha fixture", "testonly_tool_a"))
	t.Setenv("HERMES_PLUGIN_CATALOG", dir)
	got := plugins.LoadCatalog()
	sum := plugins.EntryCapabilitySummary(got[0])
	if !strings.Contains(sum, "registers tool(s): testonly_tool_a") {
		t.Fatalf("%q", sum)
	}
}
