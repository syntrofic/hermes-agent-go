package tuigateway

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOracleTUIProjects(t *testing.T) {
	replayOracleTUISuite(t, "tui_projects", nil)
}

func TestProjectProfileIsolation(t *testing.T) {
	root := t.TempDir()
	worker := filepath.Join(root, "profiles", "worker")
	if err := os.MkdirAll(worker, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERMES_HOME", worker)
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "profiles", "escape")); err != nil {
		t.Skip(err)
	}
	for name, want := range map[string]string{"": worker, "worker": worker, "WORKER": worker, "default": root, ".hermes": root, "../escape": "", "escape": "", "unknown": ""} {
		dir, ok := projectHome(name)
		if dir != want || ok != (want != "") {
			t.Errorf("profile %q got %q, %t want %q", name, dir, ok, want)
		}
	}
}

func TestOracleTUIRepos(t *testing.T) {
	replayOracleTUISuite(t, "tui_repos", nil)
}

func TestMissingScanRootIsNonAuthoritative(t *testing.T) {
	dir := t.TempDir()
	for _, repo := range []string{"first", "first/nested", "node_modules/app", ".hidden", "excluded"} {
		if err := os.MkdirAll(filepath.Join(dir, repo, ".git"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	p := repoPolicy{Enabled: true, Roots: []string{dir, filepath.Join(dir, "missing")}, Exclude: []string{filepath.Join(dir, "excluded")}}
	entries, complete := walkRepos(p)
	if complete || len(entries) != 1 || entries[0].Label != "first" {
		t.Fatalf("%+v complete %v", entries, complete)
	}
}

func TestDiscoveryPolicyCanonicalKey(t *testing.T) {
	t.Setenv("HOME", "/home/person")
	p := repoPolicy{Enabled: true, Roots: []string{"开发", "~/x", "x", "a/../x", "<abc>"}}
	if got := p.key(); got != `{"enabled":true,"exclude_paths":[],"roots":["/home/person/<abc>","/home/person/x","/home/person/\u5f00\u53d1"]}` {
		t.Fatal(got)
	}
}

func TestOracleTUIProjectTree(t *testing.T) {
	replayOracleTUISuite(t, "tui_project_tree", nil)
}
