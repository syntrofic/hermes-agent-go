package plugins

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEnsureDefaultsReportsPendingDefaultsAsOwed(t *testing.T) {
	cat := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(cat, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("testonly-default.yaml", "name: testonly-default\nrepo: https://example.invalid/TESTONLY/default\nsha: 0123456789abcdef0123456789abcdef01234567\ntier: official\ndefault: true\ndescription: d\n")
	write("testonly-optional.yaml", "name: testonly-optional\nrepo: https://example.invalid/TESTONLY/optional\nsha: 0123456789abcdef0123456789abcdef01234567\ntier: official\ndescription: d\n")
	t.Setenv("HERMES_PLUGIN_CATALOG", cat)
	home := t.TempDir()
	code, p := EnsureDefaults(context.Background(), EnsureOptions{Homes: []string{home}})
	if code != EnsureExitOwed || p.State != "owed" || len(p.Owed) != 1 || p.Owed[0] != "testonly-default" {
		t.Fatalf("code %d payload %+v", code, p)
	}
	if err := os.MkdirAll(filepath.Join(home, "plugins", "testonly-default"), 0o755); err != nil {
		t.Fatal(err)
	}
	code, p = EnsureDefaults(context.Background(), EnsureOptions{Homes: []string{home}})
	if code != EnsureExitOK || p.State != "nothing-pending" {
		t.Fatalf("code %d payload %+v", code, p)
	}
}

func TestEnsureDefaultsInstallsFromLocalGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git required")
	}
	tmp := t.TempDir()
	src := filepath.Join(tmp, "psrc")
	bare := filepath.Join(tmp, "bareplug.git")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "plugin.yaml"), []byte("name: bareplug\nversion: 0.1.0\ndescription: TESTONLY bareplug\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func(dir string, args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
			"GIT_CONFIG_NOSYSTEM=1", "HOME="+tmp,
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run(src, "init", "-q")
	run(src, "add", "plugin.yaml")
	run(src, "commit", "-qm", "init")
	run(tmp, "clone", "-q", "--bare", src, bare)
	shaOut, err := exec.Command("git", "-C", bare, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	sha := strings.TrimSpace(string(shaOut))
	repoURL := "file://" + bare

	testDefaultEntries = []CatalogEntry{{
		Name: "bareplug", Repo: repoURL, SHA: sha, Tier: "official", Category: "general", Default: true, Description: "d",
	}}
	defer func() { testDefaultEntries = nil }()
	home := t.TempDir()
	code, p := EnsureDefaults(context.Background(), EnsureOptions{Homes: []string{home}, Timeout: 60 * time.Second})
	if code != EnsureExitOK || p.State != "installed" || len(p.Installed) != 1 || p.Installed[0] != "bareplug" {
		t.Fatalf("code %d payload %+v", code, p)
	}
	if _, err := os.Stat(filepath.Join(home, "plugins", "bareplug", "plugin.yaml")); err != nil {
		t.Fatalf("tree missing: %v", err)
	}
	code, p = EnsureDefaults(context.Background(), EnsureOptions{Homes: []string{home}})
	if code != EnsureExitOK || p.State != "nothing-pending" {
		t.Fatalf("settled code %d payload %+v", code, p)
	}
}

func TestEnsureDefaultsSkippedWhenLazyDenied(t *testing.T) {
	cat := t.TempDir()
	if err := os.WriteFile(filepath.Join(cat, "x.yaml"), []byte("name: x\nrepo: https://example.invalid/x\nsha: 0123456789abcdef0123456789abcdef01234567\ntier: official\ndefault: true\ndescription: d\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERMES_PLUGIN_CATALOG", cat)
	t.Setenv("HERMES_DISABLE_LAZY_INSTALLS", "1")
	home := t.TempDir()
	code, p := EnsureDefaults(context.Background(), EnsureOptions{Homes: []string{home}})
	if code != EnsureExitSkipped || p.State != "skipped" {
		t.Fatalf("code %d payload %+v", code, p)
	}
}

func TestCatalogEntryInstallIdentifier(t *testing.T) {
	e := CatalogEntry{Repo: "https://github.com/o/r.git", Subdir: "plugins/x"}
	if got := e.InstallIdentifier(); got != "https://github.com/o/r.git#plugins/x" {
		t.Fatalf("%q", got)
	}
	e.Subdir = ""
	if got := e.InstallIdentifier(); got != "https://github.com/o/r.git" {
		t.Fatalf("%q", got)
	}
}
