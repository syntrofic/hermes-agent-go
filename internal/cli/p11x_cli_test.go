package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeSearchCatalog(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	body := `name: testonly-search
repo: https://example.invalid/TESTONLY/search.git
sha: bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
description: "TESTONLY search fixture"
maintainer: TESTONLY
tier: community
category: tools
version: "9.9.9"
capabilities:
  provides_tools:
    - testonly_search_tool
  provides_hooks: []
  provides_middleware: []
  requires_env: []
`
	if err := os.WriteFile(filepath.Join(dir, "testonly-search.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestPluginsSearchJSONCLI(t *testing.T) {
	p11fHome(t)
	t.Setenv("HERMES_PLUGIN_CATALOG", writeSearchCatalog(t))
	code, out, errOut := run("plugins", "search", "--json", "testonly")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d err=%q out=%q", code, errOut, out)
	}
	var env map[string]any
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatal(err)
	}
	if env["query"] != "testonly" {
		t.Fatalf("%#v", env)
	}
	results, _ := env["results"].([]any)
	if len(results) != 1 {
		t.Fatalf("%#v", env)
	}
}

func TestPluginsSearchEmptyAndBrowseCLI(t *testing.T) {
	p11fHome(t)
	t.Setenv("HERMES_PLUGIN_CATALOG", "")
	code, out, errOut := run("plugins", "search")
	if code != 0 || errOut != "" || out != "No catalog entries available.\n" {
		t.Fatalf("exit %d err=%q out=%q", code, errOut, out)
	}
	code, out, errOut = run("plugins", "browse")
	if code != 0 || errOut != "" || out != "No catalog entries available.\n" {
		t.Fatalf("browse exit %d err=%q out=%q", code, errOut, out)
	}
}

func TestPluginsSearchDefaultCLI(t *testing.T) {
	p11fHome(t)
	t.Setenv("HERMES_PLUGIN_CATALOG", writeSearchCatalog(t))
	code, out, errOut := run("plugins", "search", "search_tool")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d err=%q out=%q", code, errOut, out)
	}
	if !strings.Contains(out, "testonly-search") || !strings.Contains(out, "Details: hermes plugins info") {
		t.Fatalf("%q", out)
	}
}

func TestPluginsSearchMissCLI(t *testing.T) {
	p11fHome(t)
	t.Setenv("HERMES_PLUGIN_CATALOG", writeSearchCatalog(t))
	code, out, errOut := run("plugins", "search", "TESTONLY-nomatch")
	if code != 0 || errOut != "" || out != "No catalog entries matched 'TESTONLY-nomatch'\n" {
		t.Fatalf("exit %d err=%q out=%q", code, errOut, out)
	}
}
