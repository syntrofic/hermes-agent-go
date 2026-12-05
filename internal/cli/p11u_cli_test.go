package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPluginsListRemovedJSONCLI(t *testing.T) {
	home := p11fHome(t)
	catalog := t.TempDir()
	body := "removed:\n- name: TESTONLY-cli-kill\n  reason: \"TESTONLY cli reason\"\n  date: \"2026-12-06\"\n"
	if err := os.WriteFile(filepath.Join(catalog, "removed.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERMES_PLUGIN_CATALOG", catalog)

	dir := filepath.Join(home, "plugins", "TESTONLY-cli-kill")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte("name: TESTONLY-cli-kill\nversion: \"1\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	code, out, errOut := run("plugins", "list", "--json", "--no-bundled")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d err=%q out=%q", code, errOut, out)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(rows) != 1 {
		t.Fatalf("rows=%#v", rows)
	}
	if rows[0]["removed"] != "TESTONLY cli reason" {
		t.Fatalf("%#v", rows[0])
	}
	if rows[0]["source"] != "user" {
		t.Fatalf("source typography %#v", rows[0])
	}
}

func TestPluginsListRemovedDefaultFooterCLI(t *testing.T) {
	home := p11fHome(t)
	catalog := t.TempDir()
	body := "removed:\n- name: TESTONLY-cli-foot\n  reason: \"TESTONLY foot reason\"\n"
	if err := os.WriteFile(filepath.Join(catalog, "removed.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERMES_PLUGIN_CATALOG", catalog)
	dir := filepath.Join(home, "plugins", "TESTONLY-cli-foot")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte("name: TESTONLY-cli-foot\nversion: \"1\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := run("plugins", "list", "--no-bundled")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d err=%q out=%q", code, errOut, out)
	}
	want := "✗ TESTONLY-cli-foot was removed from the plugin catalog: TESTONLY foot reason"
	if !strings.Contains(out, want) {
		t.Fatalf("footer missing: %q", out)
	}
	if !strings.Contains(out, "Compact view:") {
		t.Fatalf("tips missing: %q", out)
	}
}
