package worktree

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func makeTestRepo(t *testing.T) *Repo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	t.Setenv("HOME", home)
	t.Setenv("HERMES_HOME", filepath.Join(home, ".hermes"))
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(repo, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(home, 0755); err != nil {
		t.Fatal(err)
	}
	r := New(repo, os.Getenv("HERMES_HOME"))
	mustGit(t, r, "init", "--quiet", "-b", "main")
	file(t, repo, "note.md", "initial\n")
	mustGit(t, r, "add", "note.md")
	commit(t, r, "initial")
	return r
}
func file(t *testing.T, dir, path, body string) {
	t.Helper()
	dest := filepath.Join(dir, path)
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
}
func mustGit(t *testing.T, r *Repo, args ...string) string {
	t.Helper()
	res := r.git(r.Root, args...)
	if !res.ok() {
		t.Fatalf("git %q: %v", args, res.err())
	}
	return res.trim()
}
func commit(t *testing.T, r *Repo, name string) {
	t.Helper()
	mustGit(t, r, "-c", "user.name=fixture", "-c", "user.email=test@example.invalid", "commit", "--quiet", "-m", name)
}
func TestWorktreeBranchSafety(t *testing.T) {
	r := makeTestRepo(t)
	mustGit(t, r, "branch", "spare")
	mustGit(t, r, "branch", "dev")
	mustGit(t, r, "switch", "-q", "-c", "pending")
	file(t, r.Root, "note.md", "private\n")
	mustGit(t, r, "add", "note.md")
	commit(t, r, "new")
	pending := mustGit(t, r, "rev-parse", "HEAD")
	mustGit(t, r, "switch", "-q", "main")
	tip := mustGit(t, r, "rev-parse", "main")
	dry := r.Prune(Options{DryRun: true, BranchesOnly: true})
	if len(dry.Actions) != 1 || dry.Actions[0] != "would delete branch spare (fully merged into main)" {
		t.Fatalf("%+v", dry)
	}
	mustGit(t, r, "update-ref", "refs/heads/spare", pending, tip)
	if err := r.deleteBranch("spare", tip); err == nil {
		t.Fatal("deleted a changed branch")
	}
	if mustGit(t, r, "rev-parse", "spare") != pending {
		t.Fatal("lost changed branch")
	}
	mustGit(t, r, "branch", "merged")
	result := r.Prune(Options{BranchesOnly: true})
	if len(result.Actions) != 1 || result.Actions[0] != "deleted branch merged" {
		t.Fatalf("%+v", result)
	}
	if r.out(r.Root, "rev-parse", "--verify", "refs/heads/dev") != tip {
		t.Fatal("deleted protected branch")
	}
}

func TestWorktreeArchiveRawRoundtrip(t *testing.T) {
	r := makeTestRepo(t)
	file(t, r.Root, "note.md", "staged\n")
	mustGit(t, r, "add", "note.md")
	file(t, r.Root, "note.md", "working\r\n")
	file(t, r.Root, ".gitattributes", "*.md text eol=lf\n")
	files := map[string]string{"note.md": "working\r\n", "more/request.md": "書\r\nline\n", "more/binary": "a\x00\r\nb", "odd\nname": "ok\n"}
	for path, body := range files {
		file(t, r.Root, path, body)
	}
	staged := r.staged(r.Root)
	status := mustGit(t, r, "status", "--porcelain")
	first, err := r.snapshot(r.Root, "test manual capture", 50)
	if err != nil {
		t.Fatal(err)
	}
	if first.Staged != staged || r.staged(r.Root) != staged || mustGit(t, r, "status", "--porcelain") != status {
		t.Fatal("snapshot changed the active tree")
	}
	second, err := r.snapshot(r.Root, "new capture", 50)
	if err != nil || first.Ref == second.Ref {
		t.Fatalf("ref collision: %s, %s, %v", first.Ref, second.Ref, err)
	}
	listed, err := r.findArchive(first.Ref)
	if err != nil || listed.Text("reason") != "test manual capture" || listed.Text("branch") != "main" {
		t.Fatalf("find %+v: %v", listed, err)
	}
	if _, err := r.Restore(first.Ref, r.Root); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("refused target: %v", err)
	}
	// A separate no-checkout clone gives restoreFiles an empty directory
	// and read-only access to the archive objects via Git alternates.
	dest := filepath.Join(t.TempDir(), "destination")
	mustGit(t, r, "clone", "--quiet", "--no-checkout", "--shared", r.Root, dest)
	if err := r.restoreFiles(dest, first, first.Text("index_commit")); err != nil {
		t.Fatal(err)
	}
	for path, want := range files {
		got, err := os.ReadFile(filepath.Join(dest, path))
		if err != nil || string(got) != want {
			t.Errorf("restore %s: %q %v", path, got, err)
		}
	}
	if got := r.git(dest, "show", ":note.md"); !got.ok() || got.stdout != "staged\n" {
		t.Fatalf("restored index: %+v", got)
	}
	if expired := r.expired(0); len(expired) > 0 {
		t.Fatal("zero retention expired archives")
	}
	r.now = func() time.Time { return time.Now().Add(40 * 24 * time.Hour) }
	if expired := r.expired(30); len(expired) != 2 {
		t.Fatalf("expiry: %v", expired)
	}
}

func TestWorktreeRetentionAndFilters(t *testing.T) {
	r := makeTestRepo(t)
	marker := filepath.Join(r.Home, "ran")
	mustGit(t, r, "config", "filter.Sample.clean", "touch '"+marker+"'")
	mustGit(t, r, "config", "filter.Sample.required", "true")
	file(t, r.Root, ".gitattributes", "note.md filter=Sample\n")
	file(t, r.Root, "note.md", "modified\n")
	mustGit(t, r, "status", "--porcelain")
	if exists(marker) {
		t.Fatal("git invoked a configured filter")
	}
	mustGit(t, r, "update-index", "--assume-unchanged", "note.md")
	if edits, err := r.hiddenEdits(r.Root); err != nil || len(edits) != 1 || edits[0] != "note.md" {
		t.Fatalf("hidden edits: %+v %v", edits, err)
	}
	if action, _ := r.archiveGate(r.Root, 50); action != "keep-unarchivable" {
		t.Fatalf("hidden edits not protected: %s", action)
	}
	mustGit(t, r, "update-index", "--no-assume-unchanged", "note.md")
	file(t, r.Root, "large.bin", strings.Repeat("f", 32768))
	if action, reason := r.archiveGate(r.Root, 0.01); action != "keep-large-untracked" || !strings.Contains(reason, "large.bin") {
		t.Fatalf("size gate: %s, %s", action, reason)
	}
	file(t, r.Root, "nested/.git/HEAD", "ref: refs/heads/main\n")
	if action, reason := r.blocker(r.Root, false, nil); action != "keep-unarchivable" || !strings.Contains(reason, "embedded repository") {
		t.Fatalf("embedded repo: %s, %s", action, reason)
	}
}

func TestWorktreeNoRemovalOfForeignPaths(t *testing.T) {
	r := makeTestRepo(t)
	other := t.TempDir()
	file(t, r.managed(), "t_ab19/sentinel", "task")
	file(t, r.managed(), "unknown/data", "private")
	file(t, other, "external", "unrelated")
	if err := os.Symlink(other, filepath.Join(r.managed(), "external")); err != nil {
		t.Fatal(err)
	}
	r.now = func() time.Time { return time.Now().Add(8 * 24 * time.Hour) }
	result := r.Prune(Options{TreesOnly: true})
	if len(result.Sweep) != 2 || result.Sweep[0].Action != "skip-kanban" || result.Sweep[1].Action != "keep-unarchivable" {
		t.Fatalf("sweep %+v", result)
	}
	for _, path := range []string{filepath.Join(other, "external"), filepath.Join(r.managed(), "unknown", "data"), filepath.Join(r.managed(), "t_ab19", "sentinel")} {
		if !exists(path) {
			t.Errorf("missing %s", path)
		}
	}
}
