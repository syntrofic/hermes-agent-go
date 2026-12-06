package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMcpCatalogAndInstallCLI(t *testing.T) {
	hh := oneshotHome(t)
	cat := filepath.Join(hh, "optional-mcps")
	os.MkdirAll(filepath.Join(cat, "demo"), 0o755)
	os.WriteFile(filepath.Join(cat, "demo", "manifest.yaml"), []byte(`manifest_version: 1
name: demo
description: Demo MCP
source: https://example.test
transport:
  type: stdio
  command: /usr/bin/true
auth:
  type: none
tools:
  default_excluded:
    - x_*
`), 0o644)
	t.Setenv("HERMES_OPTIONAL_MCPS", cat)

	code, so, _ := run("mcp", "catalog")
	if code != 0 || !strings.Contains(so, "demo") || !strings.Contains(so, "available") {
		t.Fatalf("catalog: %d %q", code, so)
	}
	code, so, _ = run("mcp", "install", "nosuch")
	if code != 1 || !strings.Contains(so, "not in the catalog") {
		t.Fatalf("unknown: %d %q", code, so)
	}
	code, so, se := run("mcp", "install", "demo")
	if code != 0 {
		t.Fatalf("install: %d se=%q so=%q", code, se, so)
	}
	if !strings.Contains(so, "Installed 'demo'") {
		t.Fatalf("%q", so)
	}
	code, so, _ = run("mcp")
	if code != 0 || !strings.Contains(so, "Commands:") || !strings.Contains(so, "enabled") {
		t.Fatalf("bare: %d %q", code, so)
	}
	code, so, _ = run("mcp", "picker")
	if code != 0 || strings.Contains(so, "Commands:") {
		t.Fatalf("picker should not print usage footer: %q", so)
	}
}
