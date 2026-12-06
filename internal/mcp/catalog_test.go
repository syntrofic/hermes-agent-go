package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func writeManifest(t *testing.T, root, name string, body string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestParseManifestMinimal(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "manifest.yaml")
	os.WriteFile(p, []byte(`manifest_version: 1
name: demo
description: Demo MCP
source: https://example.test
transport:
  type: stdio
  command: npx
  args: ["-y", "demo-mcp"]
auth:
  type: none
`), 0o644)
	e, err := ParseManifest(p)
	if err != nil {
		t.Fatal(err)
	}
	if e.Name != "demo" || e.Transport.Type != "stdio" || e.Transport.Command != "npx" {
		t.Fatalf("%+v", e)
	}
}

func TestParseHTTPAPIKeyRequiresEnv(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "manifest.yaml")
	os.WriteFile(p, []byte(`manifest_version: 1
name: ink
description: Ink
transport:
  type: http
  url: http://127.0.0.1:9/mcp
auth:
  type: api_key
  env: []
`), 0o644)
	_, err := ParseManifest(p)
	if err == nil || !strings.Contains(err.Error(), "MCP_INK_API_KEY") {
		t.Fatalf("want env contract error: %v", err)
	}
}

func TestListCatalogAndInstallExcluded(t *testing.T) {
	cat := t.TempDir()
	hh := t.TempDir()
	t.Setenv("HERMES_OPTIONAL_MCPS", cat)
	t.Setenv("HERMES_HOME", hh)
	t.Setenv("HOME", filepath.Dir(hh))
	writeManifest(t, cat, "fast", `manifest_version: 1
name: fast
description: Fast
source: https://example.test
transport:
  type: stdio
  command: /usr/bin/true
auth:
  type: none
tools:
  default_excluded:
    - noisy_*
`)
	entries, err := ListCatalog()
	if err != nil || len(entries) != 1 || entries[0].Name != "fast" {
		t.Fatalf("%v %#v", err, entries)
	}
	say := func(string, string) {}
	if err := InstallEntry(entries[0], true, nil, say, false); err != nil {
		t.Fatal(err)
	}
	if !IsInstalled("fast") || !IsCatalogEnabled("fast") {
		t.Fatal("not installed/enabled")
	}
	cfg, err := BuildServerConfig(entries[0], "")
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := cfg.Get("command"); v != "/usr/bin/true" {
		t.Fatalf("command %v", v)
	}
}

func TestBuildServerConfigHTTPBearer(t *testing.T) {
	e := CatalogEntry{
		Name:      "ink",
		Transport: TransportSpec{Type: "http", URL: "http://127.0.0.1:9/mcp"},
		Auth:      AuthSpec{Type: "api_key"},
	}
	cfg, err := BuildServerConfig(e, "")
	if err != nil {
		t.Fatal(err)
	}
	h, _ := cfg.Get("headers")
	hm := h.(*pyval.Map)
	auth, _ := hm.Get("Authorization")
	if auth != "Bearer ${MCP_INK_API_KEY}" {
		t.Fatalf("%v", auth)
	}
}
