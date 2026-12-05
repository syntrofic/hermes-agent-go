package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPluginsInfoCatalogCLI(t *testing.T) {
	home := p11fHome(t)
	catalog := t.TempDir()
	body := `name: testonly-info-cli
repo: https://example.invalid/TESTONLY/info-cli.git
sha: dddddddddddddddddddddddddddddddddddddddd
description: "TESTONLY cli info"
maintainer: TESTONLY
tier: official
category: tools
version: "1.2.3"
capabilities:
  provides_tools:
    - testonly_cli_tool
  provides_hooks: []
  provides_middleware: []
  requires_env: []
`
	if err := os.WriteFile(filepath.Join(catalog, "testonly-info-cli.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERMES_PLUGIN_CATALOG", catalog)

	code, out, errOut := run("plugins", "info", "testonly-info-cli")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d err=%q out=%q", code, errOut, out)
	}
	if !strings.Contains(out, "testonly-info-cli [official]") {
		t.Fatalf("%q", out)
	}
	if !strings.Contains(out, "Install:     hermes plugins install testonly-info-cli") {
		t.Fatalf("%q", out)
	}
	if strings.Contains(out, "Status:") {
		t.Fatalf("must not use show typography: %q", out)
	}
	_ = home
}

func TestPluginsInfoFallsBackToShowCLI(t *testing.T) {
	home := p11fHome(t)
	t.Setenv("HERMES_PLUGIN_CATALOG", "")
	dir := filepath.Join(home, "plugins", "TESTONLY-installed")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte("name: TESTONLY-installed\nversion: \"7\"\ndescription: installed fixture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := run("plugins", "info", "TESTONLY-installed")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d err=%q out=%q", code, errOut, out)
	}
	// Show fallback typography.
	if !strings.Contains(out, "TESTONLY-installed v7") || !strings.Contains(out, "Status:") {
		t.Fatalf("show fallback: %q", out)
	}
	if strings.Contains(out, "Install:     hermes plugins install") {
		t.Fatalf("catalog install line must not appear on show fallback: %q", out)
	}
}

func TestPluginsInfoCatalogMissNotFoundCLI(t *testing.T) {
	p11fHome(t)
	t.Setenv("HERMES_PLUGIN_CATALOG", "")
	code, out, errOut := run("plugins", "info", "TESTONLY-missing")
	if code != 1 || errOut != "" {
		t.Fatalf("exit %d err=%q out=%q", code, errOut, out)
	}
	if !strings.Contains(out, "Plugin 'TESTONLY-missing' not found.") {
		t.Fatalf("%q", out)
	}
}

func TestPluginsShowIgnoresCatalogCLI(t *testing.T) {
	home := p11fHome(t)
	catalog := t.TempDir()
	body := `name: testonly-show-cat
repo: https://example.invalid/TESTONLY/show-cat.git
sha: eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee
description: "catalog only"
maintainer: TESTONLY
tier: community
category: tools
capabilities:
  provides_tools: []
  provides_hooks: []
  provides_middleware: []
  requires_env: []
`
	if err := os.WriteFile(filepath.Join(catalog, "testonly-show-cat.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERMES_PLUGIN_CATALOG", catalog)
	// Bare show: not installed → not found (does not use catalog path).
	code, out, errOut := run("plugins", "show", "testonly-show-cat")
	if code != 1 || errOut != "" || !strings.Contains(out, "not found") {
		t.Fatalf("show must stay installed-only: exit %d err=%q out=%q", code, errOut, out)
	}
	_ = home
}
