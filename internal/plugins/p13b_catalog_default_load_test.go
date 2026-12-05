package plugins_test

import (
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestLoadCatalogDefaultSpecOfficial(t *testing.T) {
	dir := t.TempDir()
	body := testonlyCatalogYAML("testonly-default", "Default fixture", "testonly_tool") +
		"tier: official\n" +
		"default: \">=0.23.6\"\n"
	// testonlyCatalogYAML already sets tier community — override by rewriting
	body = "name: testonly-default\n" +
		"repo: https://example.invalid/TESTONLY/testonly-default.git\n" +
		"sha: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n" +
		"description: \"Default fixture\"\n" +
		"maintainer: TESTONLY\n" +
		"tier: official\n" +
		"category: tools\n" +
		"version: \"1.0.0\"\n" +
		"default: \">=0.23.6\"\n" +
		"capabilities:\n" +
		"  provides_tools:\n" +
		"    - testonly_tool\n" +
		"  provides_hooks: []\n" +
		"  provides_middleware: []\n" +
		"  requires_env: []\n"
	writeCatalogEntry(t, dir, "testonly-default.yaml", body)
	t.Setenv("HERMES_PLUGIN_CATALOG", dir)
	got := plugins.LoadCatalog()
	if len(got) != 1 || !got[0].Default {
		t.Fatalf("%#v", got)
	}
}

func TestLoadCatalogDefaultSpecFutureNotDefault(t *testing.T) {
	dir := t.TempDir()
	body := "name: testonly-future\n" +
		"repo: https://example.invalid/TESTONLY/testonly-future.git\n" +
		"sha: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n" +
		"description: \"Future default\"\n" +
		"maintainer: TESTONLY\n" +
		"tier: verified\n" +
		"category: tools\n" +
		"default: \">=99.0.0\"\n" +
		"capabilities:\n" +
		"  provides_tools: []\n" +
		"  provides_hooks: []\n" +
		"  provides_middleware: []\n" +
		"  requires_env: []\n"
	writeCatalogEntry(t, dir, "testonly-future.yaml", body)
	t.Setenv("HERMES_PLUGIN_CATALOG", dir)
	got := plugins.LoadCatalog()
	if len(got) != 1 || got[0].Default {
		t.Fatalf("future spec must not be default: %#v", got)
	}
}

func TestSearchJSONIncludesDefaultFlag(t *testing.T) {
	dir := t.TempDir()
	body := "name: testonly-defjson\n" +
		"repo: https://example.invalid/TESTONLY/testonly-defjson.git\n" +
		"sha: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n" +
		"description: \"json default\"\n" +
		"maintainer: TESTONLY\n" +
		"tier: official\n" +
		"category: tools\n" +
		"default: true\n" +
		"capabilities:\n" +
		"  provides_tools: []\n" +
		"  provides_hooks: []\n" +
		"  provides_middleware: []\n" +
		"  requires_env: []\n"
	writeCatalogEntry(t, dir, "testonly-defjson.yaml", body)
	t.Setenv("HERMES_PLUGIN_CATALOG", dir)
	out := plugins.FormatSearch("testonly-defjson", true)
	if !containsDefaultTrue(out) {
		t.Fatalf("want default true in JSON: %s", out)
	}
}

func containsDefaultTrue(s string) bool {
	return strings.Contains(s, `"default": true`)
}
