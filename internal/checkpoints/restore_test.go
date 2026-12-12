package checkpoints

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func gitFixture(t *testing.T, m *Manager) {
	t.Helper()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "tracked.txt"}, {"commit", "-qm", "fixture"}} {
		c := exec.Command("git", args...)
		c.Dir = m.Dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatal(string(out), err)
		}
	}
}

func gitState(t *testing.T, m *Manager) (string, string) {
	t.Helper()
	run := func(args ...string) string {
		c := exec.Command("git", args...)
		c.Dir = m.Dir
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatal(string(out), err)
		}
		return string(out)
	}
	return run("rev-parse", "HEAD"), run("ls-files", "--stage")
}

func TestSafeRestorePreservesUserEdits(t *testing.T) {
	m := fixture(t)
	gitFixture(t, m)
	head, index := gitState(t, m)
	capture(t, m, "baseline")
	baseline := m.List()[0].Hash
	put(t, m, "tracked.txt", "agent edit\n")
	agentSum := digest(filepath.Join(m.Dir, "tracked.txt"))
	put(t, m, "agent-created.txt", "created\n")
	createdSum := digest(filepath.Join(m.Dir, "agent-created.txt"))
	put(t, m, "user-edit.txt", "user edit\n")
	put(t, m, "user-delete.txt", "before user edit\n")
	capture(t, m, "files existed")
	put(t, m, "tracked.txt", "agent edit\n")
	put(t, m, "user-edit.txt", "user edit\n")
	put(t, m, "user-delete.txt", "agent edit\n")
	userSum := digest(filepath.Join(m.Dir, "user-edit.txt"))
	put(t, m, "user-edit.txt", "hand-edited after the agent write\n")
	for _, row := range []struct{ path, sum string }{{"tracked.txt", agentSum}, {"agent-created.txt", createdSum}, {"user-edit.txt", userSum}, {"user-delete.txt", userSum}} {
		m.RecordResult(filepath.Join(m.Dir, row.path), row.sum)
	}
	if err := os.Remove(filepath.Join(m.Dir, "agent-created.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(m.Dir, "user-delete.txt")); err != nil {
		t.Fatal(err)
	}
	r := m.Restore(baseline, "", true)
	if !r.Success {
		t.Fatal(r)
	}
	if got := readFile(t, m, "tracked.txt"); got != "before\n" {
		t.Fatalf("restored %q", got)
	}
	if _, err := os.Stat(filepath.Join(m.Dir, "agent-created.txt")); !os.IsNotExist(err) {
		t.Fatalf("agent-created file remains: %v", err)
	}
	if got := readFile(t, m, "user-edit.txt"); got != "hand-edited after the agent write\n" {
		t.Fatalf("user edit clobbered: %q", got)
	}
	if _, err := os.Stat(filepath.Join(m.Dir, "user-delete.txt")); !os.IsNotExist(err) {
		t.Fatalf("user delete not preserved: %v", err)
	}
	if len(r.SkippedUserEdits) != 1 || r.SkippedUserEdits[0] != "user-edit.txt" {
		t.Fatal(r)
	}
	rows := m.List()
	if len(rows) != 3 || !strings.HasPrefix(rows[0].Reason, "pre-rollback snapshot") {
		t.Fatal(rows)
	}
	if gotHead, gotIndex := gitState(t, m); gotHead != head || gotIndex != index {
		t.Fatal("project Git HEAD/index changed", gotHead, gotIndex)
	}
}

func TestSafeRestoreDeletedTrackedFile(t *testing.T) {
	m := fixture(t)
	capture(t, m, "baseline")
	baseline := m.List()[0].Hash
	put(t, m, "tracked.txt", "agent edit\n")
	m.RecordResult(filepath.Join(m.Dir, "tracked.txt"), digest(filepath.Join(m.Dir, "tracked.txt")))
	if err := os.Remove(filepath.Join(m.Dir, "tracked.txt")); err != nil {
		t.Fatal(err)
	}
	r := m.Restore(baseline, "", true)
	if !r.Success || readFile(t, m, "tracked.txt") != "before\n" {
		t.Fatal(r, readFile(t, m, "tracked.txt"))
	}
}

func TestExplicitRestoreSelection(t *testing.T) {
	m := fixture(t)
	put(t, m, "dir/a b.txt", "baseline\n")
	put(t, m, "dir/a1.txt", "baseline\n")
	capture(t, m, "baseline")
	baseline := m.List()[0].Hash
	put(t, m, "dir/a b.txt", "edited\n")
	put(t, m, "dir/a1.txt", "edited\n")
	r := m.Restore("1", "dir/a b.txt", false)
	if !r.Success || readFile(t, m, "dir/a b.txt") != "baseline\n" || readFile(t, m, "dir/a1.txt") != "edited\n" {
		t.Fatal(r)
	}
	put(t, m, "dir/a1.txt", "edited again\n")
	r = m.Restore(baseline, "dir/a1.txt", false)
	if !r.Success || readFile(t, m, "dir/a1.txt") != "baseline\n" {
		t.Fatal(r)
	}
}

func TestRestoreRefusesUnsafePathsBeforeMutation(t *testing.T) {
	m := fixture(t)
	capture(t, m, "baseline")
	put(t, m, "tracked.txt", "edited\n")
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(m.Dir, "escape")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "missing"), filepath.Join(m.Dir, "dangling")); err != nil {
		t.Fatal(err)
	}
	before := len(m.List())
	for _, path := range []string{"../outside", "escape/file.txt", "dangling/file.txt"} {
		r := m.Restore("1", path, false)
		if r.Success || r.Error == "" {
			t.Fatalf("accepted %q: %+v", path, r)
		}
	}
	if readFile(t, m, "tracked.txt") != "edited\n" || len(m.List()) != before {
		t.Fatal("unsafe restore modified state")
	}
}

func TestRestoreRefusesNestedRepository(t *testing.T) {
	m := fixture(t)
	nested := filepath.Join(m.Dir, "vendor", "nested")
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", nested, "init", "-q").CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	c := exec.Command("git", "-C", nested, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-qm", "nested")
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	if err := os.WriteFile(filepath.Join(nested, "a.txt"), []byte("nested\n"), 0600); err != nil {
		t.Fatal(err)
	}
	capture(t, m, "nested baseline")
	baseline := m.List()[0].Hash
	put(t, m, "tracked.txt", "edited\n")
	r := m.Restore(baseline, "vendor/nested", false)
	if r.Success || len(r.NestedRepos) != 1 || readFile(t, m, "tracked.txt") != "edited\n" {
		t.Fatal(r)
	}
	r = m.Restore(baseline, "tracked.txt", false)
	if !r.Success {
		t.Fatal(r)
	}
}

func readFile(t *testing.T, m *Manager, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(m.Dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
