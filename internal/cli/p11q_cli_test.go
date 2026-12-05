package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPluginsListIncludesBundledFixture(t *testing.T) {
	_ = p11fHome(t)
	bundled := t.TempDir()
	t.Setenv("HERMES_BUNDLED_PLUGINS", bundled)
	dir := filepath.Join(bundled, "testonly-cli-b")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(
		"name: testonly-cli-b\nversion: \"1\"\nkind: platform\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, so, se := run("plugins", "list", "--json")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(so), &rows); err != nil {
		t.Fatalf("%v\n%s", err, so)
	}
	if len(rows) != 1 || rows[0]["source"] != "bundled" || rows[0]["name"] != "testonly-cli-b" {
		t.Fatalf("%#v", rows)
	}
	if rows[0]["status"] != "enabled" {
		t.Fatalf("bundled platform should default-on: %#v", rows[0])
	}
}

func TestPluginsShowBundledAndEntryPoint(t *testing.T) {
	_ = p11fHome(t)
	bundled := t.TempDir()
	t.Setenv("HERMES_BUNDLED_PLUGINS", bundled)
	dir := filepath.Join(bundled, "testonly-show-b")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(
		"name: testonly-show-b\nversion: \"1\"\ndescription: Bundled fixture\nkind: backend\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, so, se := run("plugins", "show", "testonly-show-b")
	if code != 0 || se != "" {
		t.Fatalf("bundled show exit %d stderr=%q stdout=%q", code, se, so)
	}
	if !strings.Contains(so, "Source: bundled") || !strings.Contains(so, "testonly-show-b") {
		t.Fatalf("%q", so)
	}
	if strings.Contains(so, "Runs in:") {
		t.Fatalf("bundled show must omit Runs in: %q", so)
	}

	site := t.TempDir()
	t.Setenv("PYTHONPATH", site)
	dist := filepath.Join(site, "testonly_cli_ep-1.dist-info")
	if err := os.MkdirAll(dist, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dist, "METADATA"), []byte(
		"Name: testonly-cli-ep\nVersion: 1.0\nSummary: TESTONLY EP\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dist, "entry_points.txt"), []byte(
		"[hermes_agent.plugins]\ntestonly-cli-ep = testonly_cli_ep:register\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, so, se = run("plugins", "show", "testonly-cli-ep")
	if code != 0 || se != "" {
		t.Fatalf("ep show exit %d stderr=%q stdout=%q", code, se, so)
	}
	if !strings.Contains(so, "Source: entrypoint") || !strings.Contains(so, "testonly-cli-ep") {
		t.Fatalf("%q", so)
	}
	if strings.Contains(so, "Runs in:") {
		t.Fatalf("entrypoint show must omit Runs in (no plugin dir): %q", so)
	}
}

func TestPluginsListEmptyStillEmptyWithoutFixtures(t *testing.T) {
	p11fHome(t)
	// oneshotHome clears bundled/PYTHONPATH; empty typography must remain.
	code, so, se := run("plugins", "list")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q", code, se)
	}
	want := "No plugins installed.\nInstall with: hermes plugins install owner/repo\n"
	if so != want {
		t.Fatalf("stdout %q", so)
	}
}
