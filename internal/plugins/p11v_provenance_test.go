package plugins_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func writeGitMarker(t *testing.T, dir string) {
	t.Helper()
	git := filepath.Join(dir, ".git")
	if err := os.MkdirAll(git, 0o755); err != nil {
		t.Fatal(err)
	}
	// Minimal config so the marker is a real dir; list never runs git.
	if err := os.WriteFile(filepath.Join(git, "config"), []byte("[core]\n\trepositoryformatversion = 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestClassifyProvenance2x2(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_BUNDLED_PLUGINS", "")
	t.Setenv("HERMES_PLUGIN_CATALOG", "")

	manDir := writeUserPlugin(t, home, "TESTONLY-manual", "name: TESTONLY-manual\nversion: \"1\"\n")
	driftDir := writeUserPlugin(t, home, "TESTONLY-drift", "name: TESTONLY-drift\nversion: \"1\"\n")
	selfDir := writeUserPlugin(t, home, "TESTONLY-self", "name: TESTONLY-self\nversion: \"1\"\n")
	writeGitMarker(t, selfDir)
	gitDir := writeUserPlugin(t, home, "TESTONLY-git", "name: TESTONLY-git\nversion: \"1\"\n")
	writeGitMarker(t, gitDir)

	writeInstallMetadata(t, home, `{
  "TESTONLY-drift": {"source": "https://example.invalid/TESTONLY/drift.git"},
  "TESTONLY-git": {"source": "https://example.invalid/TESTONLY/git.git", "revision": "abc"}
}`)
	meta := plugins.ReadInstallMetadata(home)

	cases := []struct {
		dir  string
		want string
	}{
		{manDir, plugins.ProvenanceManual},
		{driftDir, plugins.ProvenanceDrift},
		{selfDir, plugins.ProvenanceSelfCloned},
		{gitDir, plugins.ProvenanceGit},
	}
	for _, tc := range cases {
		if got := plugins.ClassifyProvenance(tc.dir, meta); got != tc.want {
			t.Fatalf("%s: got %q want %q", filepath.Base(tc.dir), got, tc.want)
		}
	}
}

func TestClassifyProvenanceSymlinkGitEscapeRefused(t *testing.T) {
	home := t.TempDir()
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(outside, "evil"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir := writeUserPlugin(t, home, "TESTONLY-escape", "name: TESTONLY-escape\nversion: \"1\"\n")
	if err := os.Symlink(filepath.Join(outside, "evil"), filepath.Join(dir, ".git")); err != nil {
		t.Fatal(err)
	}
	// Escaping symlink → no git marker → manual (no sidecar row).
	if got := plugins.ClassifyProvenance(dir, nil); got != plugins.ProvenanceManual {
		t.Fatalf("got %q", got)
	}
}

func TestListDefaultProvenanceSubrows(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_BUNDLED_PLUGINS", "")
	t.Setenv("HERMES_PLUGIN_CATALOG", "")

	writeUserPlugin(t, home, "TESTONLY-manual", "name: TESTONLY-manual\nversion: \"1\"\n")
	selfDir := writeUserPlugin(t, home, "TESTONLY-self", "name: TESTONLY-self\nversion: \"1\"\n")
	writeGitMarker(t, selfDir)
	gitDir := writeUserPlugin(t, home, "TESTONLY-git", "name: TESTONLY-git\nversion: \"1\"\n")
	writeGitMarker(t, gitDir)
	writeInstallMetadata(t, home, `{
  "TESTONLY-git": {"source": "https://example.invalid/TESTONLY/git.git"}
}`)

	root := plugins.UserPluginsDir(home)
	meta := plugins.ReadInstallMetadata(home)
	all := plugins.DiscoverAll(home)
	out := plugins.Format(all, plugins.ListOpts{NoBundled: true}, nil, nil, nil, root, meta)

	if !strings.Contains(out, "provenance: manual") {
		t.Fatalf("manual subrow missing: %q", out)
	}
	if !strings.Contains(out, "provenance: self-cloned") {
		t.Fatalf("self-cloned subrow missing: %q", out)
	}
	if strings.Contains(out, "provenance: git") {
		t.Fatalf("git class must not emit subrow: %q", out)
	}
	// Subrow sits in the name column of the compact layout.
	if !strings.Contains(out, "provenance: manual\n") && !strings.Contains(out, "provenance: manual") {
		t.Fatalf("unexpected: %q", out)
	}
}

func TestListProvenanceSkippedForCatalogSource(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_BUNDLED_PLUGINS", "")
	t.Setenv("HERMES_PLUGIN_CATALOG", "")
	dir := writeUserPlugin(t, home, "TESTONLY-cat", "name: TESTONLY-cat\nversion: \"1\"\n")
	_ = dir
	writeInstallMetadata(t, home, `{
  "TESTONLY-cat": {
    "catalog": {"name": "TESTONLY-cat", "tier": "community", "sha": "cccccccccccccccccccccccccccccccccccccccc", "repo": "https://example.invalid/TESTONLY/cat.git"}
  }
}`)
	root := plugins.UserPluginsDir(home)
	meta := plugins.ReadInstallMetadata(home)
	out := plugins.Format(plugins.DiscoverAll(home), plugins.ListOpts{NoBundled: true}, nil, nil, nil, root, meta)
	if strings.Contains(out, "provenance:") {
		t.Fatalf("catalog Source must skip provenance subrow (official gate): %q", out)
	}
	if !strings.Contains(out, "catalog:community@cccccccc") {
		t.Fatalf("catalog Source missing: %q", out)
	}
}

func TestListJSONOmitsProvenanceAndPlainOmitsSubrows(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_BUNDLED_PLUGINS", "")
	t.Setenv("HERMES_PLUGIN_CATALOG", "")
	writeUserPlugin(t, home, "TESTONLY-manual", "name: TESTONLY-manual\nversion: \"1\"\n")
	root := plugins.UserPluginsDir(home)
	all := plugins.DiscoverAll(home)

	jsonOut := plugins.Format(all, plugins.ListOpts{JSON: true, NoBundled: true}, nil, nil, nil, root, nil)
	if strings.Contains(jsonOut, "provenance") {
		t.Fatalf("JSON must omit provenance: %q", jsonOut)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(jsonOut), &rows); err != nil {
		t.Fatal(err)
	}
	if _, ok := rows[0]["provenance"]; ok {
		t.Fatalf("unexpected provenance key: %#v", rows[0])
	}

	plain := plugins.Format(all, plugins.ListOpts{Plain: true, NoBundled: true}, nil, nil, nil, root, nil)
	if strings.Contains(plain, "provenance:") {
		t.Fatalf("plain must omit provenance subrows: %q", plain)
	}
}

func TestListProvenanceDoesNotWriteMetadata(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_BUNDLED_PLUGINS", "")
	t.Setenv("HERMES_PLUGIN_CATALOG", "")
	writeUserPlugin(t, home, "TESTONLY-nowrite", "name: TESTONLY-nowrite\nversion: \"1\"\n")
	metaPath := plugins.InstallMetadataPath(home)
	root := plugins.UserPluginsDir(home)
	_ = plugins.Format(plugins.DiscoverAll(home), plugins.ListOpts{NoBundled: true}, nil, nil, nil, root, nil)
	if _, err := os.Stat(metaPath); !os.IsNotExist(err) {
		t.Fatalf("must not create metadata: %v", err)
	}
}
