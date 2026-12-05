package plugins_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func writeCatalogEntry(t *testing.T, dir, file, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func testonlyCatalogYAML(name, desc string, tools ...string) string {
	toolsYAML := ""
	for _, tool := range tools {
		toolsYAML += "    - " + tool + "\n"
	}
	if toolsYAML == "" {
		toolsYAML = "    []\n"
	} else {
		toolsYAML = "\n" + toolsYAML
	}
	return "name: " + name + "\n" +
		"repo: https://example.invalid/TESTONLY/" + name + ".git\n" +
		"sha: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n" +
		"description: \"" + desc + "\"\n" +
		"maintainer: TESTONLY\n" +
		"tier: community\n" +
		"category: tools\n" +
		"version: \"1.0.0\"\n" +
		"capabilities:\n" +
		"  provides_tools:" + toolsYAML +
		"  provides_hooks: []\n" +
		"  provides_middleware: []\n" +
		"  requires_env: []\n"
}

func TestLoadCatalogFixtureOnly(t *testing.T) {
	dir := t.TempDir()
	writeCatalogEntry(t, dir, "testonly-alpha.yaml", testonlyCatalogYAML("testonly-alpha", "Alpha fixture", "testonly_tool_a"))
	writeCatalogEntry(t, dir, "removed.yaml", "removed:\n- name: TESTONLY-killed\n  reason: x\n")
	writeCatalogEntry(t, dir, "bad.yaml", "name: BAD NAME\nrepo: http://not-https\nsha: short\n")
	t.Setenv("HERMES_PLUGIN_CATALOG", dir)
	got := plugins.LoadCatalog()
	if len(got) != 1 || got[0].Name != "testonly-alpha" {
		t.Fatalf("%#v", got)
	}
}

func TestLoadCatalogUnsetEmpty(t *testing.T) {
	t.Setenv("HERMES_PLUGIN_CATALOG", "")
	if got := plugins.LoadCatalog(); len(got) != 0 {
		t.Fatalf("%#v", got)
	}
}

func TestLoadCatalogSymlinkRefused(t *testing.T) {
	outside := t.TempDir()
	writeCatalogEntry(t, outside, "testonly-escape.yaml", testonlyCatalogYAML("testonly-escape", "no"))
	dir := t.TempDir()
	if err := os.Symlink(filepath.Join(outside, "testonly-escape.yaml"), filepath.Join(dir, "testonly-escape.yaml")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERMES_PLUGIN_CATALOG", dir)
	if got := plugins.LoadCatalog(); len(got) != 0 {
		t.Fatalf("symlink refused: %#v", got)
	}
}

func TestFilterCatalogByNameDescTools(t *testing.T) {
	dir := t.TempDir()
	writeCatalogEntry(t, dir, "testonly-alpha.yaml", testonlyCatalogYAML("testonly-alpha", "Alpha widget", "testonly_tool_a"))
	writeCatalogEntry(t, dir, "testonly-beta.yaml", testonlyCatalogYAML("testonly-beta", "Beta gadget", "other_tool"))
	t.Setenv("HERMES_PLUGIN_CATALOG", dir)
	all := plugins.LoadCatalog()
	if len(plugins.FilterCatalog(all, "alpha")) != 1 {
		t.Fatal("name")
	}
	if len(plugins.FilterCatalog(all, "gadget")) != 1 {
		t.Fatal("desc")
	}
	if len(plugins.FilterCatalog(all, "testonly_tool_a")) != 1 {
		t.Fatal("tool")
	}
	if len(plugins.FilterCatalog(all, "")) != 2 {
		t.Fatal("empty")
	}
	if len(plugins.FilterCatalog(all, "TESTONLY-nomatch")) != 0 {
		t.Fatal("miss")
	}
}

func TestFormatSearchJSONAndEmpty(t *testing.T) {
	dir := t.TempDir()
	writeCatalogEntry(t, dir, "testonly-alpha.yaml", testonlyCatalogYAML("testonly-alpha", "Alpha fixture", "testonly_tool_a"))
	t.Setenv("HERMES_PLUGIN_CATALOG", dir)

	out := plugins.FormatSearch("alpha", true)
	var env plugins.SearchJSON
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatal(err)
	}
	if env.Query != "alpha" || len(env.Results) != 1 || env.Results[0].Name != "testonly-alpha" {
		t.Fatalf("%#v", env)
	}
	if env.Results[0].NeedsNewerHermes != nil {
		t.Fatalf("satisfied entry: needs_newer_hermes want null, got %#v", env.Results[0].NeedsNewerHermes)
	}
	if env.Results[0].SHA != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
		t.Fatalf("sha %q", env.Results[0].SHA)
	}

	miss := plugins.FormatSearch("TESTONLY-nomatch", false)
	if miss != plugins.FormatSearchEmptyMatched("TESTONLY-nomatch") {
		t.Fatalf("%q", miss)
	}
	t.Setenv("HERMES_PLUGIN_CATALOG", "")
	empty := plugins.FormatSearch("", false)
	if empty != plugins.FormatSearchEmptyCatalog {
		t.Fatalf("%q", empty)
	}
}

func TestFormatSearchDefaultTypography(t *testing.T) {
	dir := t.TempDir()
	writeCatalogEntry(t, dir, "testonly-alpha.yaml", testonlyCatalogYAML("testonly-alpha", "Alpha fixture", "testonly_tool_a"))
	t.Setenv("HERMES_PLUGIN_CATALOG", dir)
	out := plugins.FormatSearch("", false)
	if !strings.Contains(out, "testonly-alpha") || !strings.Contains(out, "community") {
		t.Fatalf("%q", out)
	}
	if !strings.Contains(out, "1.0.0 @ aaaaaaaa") {
		t.Fatalf("pin %q", out)
	}
	if !strings.Contains(out, "1 tool") {
		t.Fatalf("caps %q", out)
	}
	if !strings.Contains(out, plugins.FormatSearchFooter) {
		t.Fatalf("footer %q", out)
	}
}

func TestFormatSearchDoesNotWrite(t *testing.T) {
	home := t.TempDir()
	dir := t.TempDir()
	writeCatalogEntry(t, dir, "testonly-alpha.yaml", testonlyCatalogYAML("testonly-alpha", "Alpha"))
	t.Setenv("HERMES_PLUGIN_CATALOG", dir)
	t.Setenv("HERMES_HOME", home)
	_ = plugins.FormatSearch("alpha", true)
	if ents, _ := os.ReadDir(home); len(ents) != 0 {
		t.Fatalf("must not write home: %v", ents)
	}
}
