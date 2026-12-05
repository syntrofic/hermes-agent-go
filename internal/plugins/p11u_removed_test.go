package plugins_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func writeRemovedCatalog(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "removed.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestNormalizeRepoAndMatchRemoved(t *testing.T) {
	entries := []plugins.RemovedEntry{
		{Name: "TESTONLY-killed", Reason: "TESTONLY fixture kill", Date: "2026-01-01"},
		{Name: "TESTONLY-repo-hit", Repo: "https://github.com/Evil/Bad.git", Reason: "TESTONLY repo kill"},
	}
	if got := plugins.MatchRemoved("TESTONLY-killed", entries); got == nil || got.Reason != "TESTONLY fixture kill" {
		t.Fatalf("name match: %#v", got)
	}
	if got := plugins.MatchRemoved("git@github.com:Evil/Bad.git", entries); got == nil || got.Name != "TESTONLY-repo-hit" {
		t.Fatalf("repo match: %#v", got)
	}
	if got := plugins.MatchRemoved("TESTONLY-alive", entries); got != nil {
		t.Fatalf("want nil, got %#v", got)
	}
}

func TestLoadRemovedYAMLAndCacheNoNetwork(t *testing.T) {
	catalog := writeRemovedCatalog(t, `removed:
- name: TESTONLY-yaml-kill
  reason: "TESTONLY from removed.yaml"
  date: "2026-12-01"
`)
	t.Setenv("HERMES_PLUGIN_CATALOG", catalog)
	home := t.TempDir()
	cacheDir := filepath.Join(home, "cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cacheBody := `{
  "removed": [
    {"name": "TESTONLY-cache-kill", "reason": "TESTONLY from cache", "date": "2026-12-02"}
  ]
}`
	if err := os.WriteFile(filepath.Join(cacheDir, "plugin-catalog.json"), []byte(cacheBody), 0o644); err != nil {
		t.Fatal(err)
	}
	got := plugins.LoadRemovedEntries(home)
	if len(got) != 2 {
		t.Fatalf("want 2 entries, got %#v", got)
	}
	if got[0].Name != "TESTONLY-yaml-kill" || got[1].Name != "TESTONLY-cache-kill" {
		t.Fatalf("order/names: %#v", got)
	}
}

func TestLoadRemovedRefusesSymlinkEscape(t *testing.T) {
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.yaml"), []byte("removed:\n- name: TESTONLY-escape\n  reason: no\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	catalog := t.TempDir()
	if err := os.Symlink(filepath.Join(outside, "secret.yaml"), filepath.Join(catalog, "removed.yaml")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERMES_PLUGIN_CATALOG", catalog)
	if got := plugins.LoadRemovedEntries(""); len(got) != 0 {
		t.Fatalf("symlink file must be refused, got %#v", got)
	}
}

func TestRemovedAnnotationByNameAndCatalogRepo(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_BUNDLED_PLUGINS", "")
	catalog := writeRemovedCatalog(t, `removed:
- name: TESTONLY-by-name
  reason: "TESTONLY name reason"
- name: TESTONLY-other
  repo: "https://github.com/TESTONLY/evil.git"
  reason: "TESTONLY repo reason"
`)
	t.Setenv("HERMES_PLUGIN_CATALOG", catalog)

	dir := writeUserPlugin(t, home, "TESTONLY-by-name", "name: TESTONLY-by-name\nversion: \"1\"\n")
	root := plugins.UserPluginsDir(home)
	entries := plugins.LoadRemovedEntries(home)
	e := plugins.Entry{Name: "TESTONLY-by-name", Dir: dir, Source: "user", Version: "1"}
	if got := plugins.RemovedAnnotation(e, root, nil, entries); got != "TESTONLY name reason" {
		t.Fatalf("by name: %q", got)
	}

	dir2 := writeUserPlugin(t, home, "testonly-renamed", "name: testonly-renamed\nversion: \"1\"\n")
	body := `{
  "testonly-renamed": {
    "catalog": {
      "name": "TESTONLY-other",
      "repo": "https://github.com/TESTONLY/evil.git",
      "tier": "community",
      "sha": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
    }
  }
}`
	writeInstallMetadata(t, home, body)
	meta := plugins.ReadInstallMetadata(home)
	e2 := plugins.Entry{Name: "testonly-renamed", Dir: dir2, Source: "user", Version: "1"}
	if got := plugins.RemovedAnnotation(e2, root, meta, entries); got != "TESTONLY repo reason" {
		t.Fatalf("by catalog repo: %q", got)
	}
}

func TestListJSONRemovedFieldAndDefaultFooter(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_BUNDLED_PLUGINS", "")
	catalog := writeRemovedCatalog(t, `removed:
- name: TESTONLY-list-kill
  reason: "TESTONLY list footer reason"
`)
	t.Setenv("HERMES_PLUGIN_CATALOG", catalog)
	writeUserPlugin(t, home, "TESTONLY-list-kill", "name: TESTONLY-list-kill\nversion: \"9\"\ndescription: killed fixture\n")
	writeUserPlugin(t, home, "testonly-alive", "name: testonly-alive\nversion: \"1\"\ndescription: alive fixture\n")

	root := plugins.UserPluginsDir(home)
	all := plugins.DiscoverAll(home)
	jsonOut := plugins.Format(all, plugins.ListOpts{JSON: true, NoBundled: true}, nil, nil, nil, root, nil)
	var rows []plugins.Row
	if err := json.Unmarshal([]byte(jsonOut), &rows); err != nil {
		t.Fatal(err)
	}
	by := map[string]plugins.Row{}
	for _, r := range rows {
		by[r.Name] = r
	}
	if by["TESTONLY-list-kill"].Removed != "TESTONLY list footer reason" {
		t.Fatalf("json removed: %#v", by["TESTONLY-list-kill"])
	}
	if by["testonly-alive"].Removed != "" {
		t.Fatalf("alive should be empty removed: %#v", by["testonly-alive"])
	}
	// Source column must stay discovery/catalog (not the removed reason).
	if by["TESTONLY-list-kill"].Source != "user" {
		t.Fatalf("source typography: %q", by["TESTONLY-list-kill"].Source)
	}

	plain := plugins.Format(all, plugins.ListOpts{Plain: true, NoBundled: true}, nil, nil, nil, root, nil)
	if strings.Contains(plain, "was removed from the plugin catalog") {
		t.Fatalf("plain path must omit removed footers: %q", plain)
	}

	def := plugins.Format(all, plugins.ListOpts{NoBundled: true}, nil, nil, nil, root, nil)
	wantLine := "✗ TESTONLY-list-kill was removed from the plugin catalog: TESTONLY list footer reason"
	if !strings.Contains(def, wantLine) {
		t.Fatalf("default footer missing: %q", def)
	}
	if !strings.Contains(def, "Compact view:") {
		t.Fatalf("tip footers missing: %q", def)
	}
}

func TestListRemovedDoesNotWriteMetadata(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_BUNDLED_PLUGINS", "")
	catalog := writeRemovedCatalog(t, `removed:
- name: TESTONLY-nowrite
  reason: "TESTONLY"
`)
	t.Setenv("HERMES_PLUGIN_CATALOG", catalog)
	writeUserPlugin(t, home, "TESTONLY-nowrite", "name: TESTONLY-nowrite\nversion: \"1\"\n")
	metaPath := plugins.InstallMetadataPath(home)
	if _, err := os.Stat(metaPath); !os.IsNotExist(err) {
		t.Fatalf("metadata should not exist yet: %v", err)
	}
	root := plugins.UserPluginsDir(home)
	_ = plugins.Format(plugins.DiscoverAll(home), plugins.ListOpts{JSON: true, NoBundled: true}, nil, nil, nil, root, nil)
	if _, err := os.Stat(metaPath); !os.IsNotExist(err) {
		t.Fatalf("list must not create install metadata: %v", err)
	}
}
