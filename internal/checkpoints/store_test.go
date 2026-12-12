package checkpoints

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func fixture(t *testing.T) *Manager {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("HERMES_HOME", filepath.Join(root, "profile"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	for _, k := range []string{"GIT_DIR", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_WORK_TREE", "GIT_OBJECT_DIRECTORY", "GIT_CONFIG_COUNT"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	dir := filepath.Join(root, "project")
	if e := os.MkdirAll(dir, 0700); e != nil {
		t.Fatal(e)
	}
	m := New(os.Getenv("HERMES_HOME"), dir, true)
	put(t, m, "tracked.txt", "before\n")
	return m
}
func put(t *testing.T, m *Manager, name, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(m.Dir, name)), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.Dir, name), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}
func capture(t *testing.T, m *Manager, reason string) {
	t.Helper()
	if ok, e := m.Capture(reason); e != nil || !ok {
		t.Fatalf("capture %v: %v", ok, e)
	}
}
func TestCheckpointHistory(t *testing.T) {
	m := fixture(t)
	git := func(args ...string) string {
		c := exec.Command("git", args...)
		c.Dir = m.Dir
		b, e := c.CombinedOutput()
		if e != nil {
			t.Fatal(string(b), e)
		}
		return string(b)
	}
	git("init", "-q", "-b", "main")
	git("add", "tracked.txt")
	base := git("ls-files", "--stage")
	put(t, m, ".env", "test fixture")
	put(t, m, ".gitignore", "ignore-me\n")
	put(t, m, "ignore-me", "ignored")
	capture(t, m, "first")
	if taken, e := m.Capture("unchanged"); taken || e != nil {
		t.Fatal(taken, e)
	}
	put(t, m, "tracked.txt", "edited\n")
	put(t, m, "new file.txt", "added\n")
	put(t, m, ".env", "updated")
	d, e := m.Diff("1")
	if e != nil || !strings.Contains(d.Text, "+edited") || !strings.Contains(d.Text, "new file.txt") || strings.Contains(d.Text, ".env") {
		t.Fatal(d, e)
	}
	capture(t, m, "next | reason")
	h := m.List()
	if len(h) != 2 || h[0].Reason != "next | reason" || h[0].Added != 2 || h[0].Removed != 1 || h[0].TakenAt == 0 {
		t.Fatal(h)
	}
	if got := git("ls-files", "--stage"); got != base {
		t.Fatal(got)
	}
	if _, e = m.Diff("--help"); e == nil {
		t.Error("accepted bad ref")
	}
	if ok, e := New(m.Home, os.Getenv("HOME"), true).Capture("unsafe"); ok || e == nil {
		t.Error("captured home")
	}
}
func TestCheckpointInterop(t *testing.T) {
	python := os.Getenv("HERMES_CHECKPOINT_ORACLE")
	if python == "" {
		t.Skip("set HERMES_CHECKPOINT_ORACLE to a v0.23.6 Python interpreter")
	}
	originalHome := os.Getenv("HOME")
	m := fixture(t)
	capture(t, m, "Go baseline")
	put(t, m, "tracked.txt", "edited\n")
	c := exec.Command(python, "testdata/roundtrip.py", m.Dir)
	c.Env = append(os.Environ(), "HERMES_SRC="+filepath.Join(originalHome, ".cache", "hermes-migration", "src-hermes"))
	if out, e := c.CombinedOutput(); e != nil {
		t.Fatal(e, string(out))
	} else {
		t.Log(string(out))
	}
	rows := m.List()
	if len(rows) != 2 || rows[0].Reason != "Python baseline" || rows[1].Reason != "Go baseline" {
		t.Fatal(rows)
	}
	put(t, m, "tracked.txt", "final\n")
	d, e := m.Diff(rows[0].Short)
	if e != nil || !strings.Contains(d.Text, "-edited\n+final") {
		t.Fatal(d, e)
	}
}

func TestCheckpointPruningPreservesRetainedMetadata(t *testing.T) {
	m := fixture(t)
	m.MaxSnapshots = 2
	for i, text := range []string{"one\n", "two\n", "three\n"} {
		put(t, m, "tracked.txt", text)
		capture(t, m, fmt.Sprintf("snapshot %d", i+1))
	}
	rows := m.List()
	if len(rows) != 2 || rows[0].Reason != "snapshot 3" || rows[1].Reason != "snapshot 2" {
		t.Fatal(rows)
	}
	if rows[0].TakenAt == 0 || rows[0].TakenAt < rows[1].TakenAt {
		t.Fatal(rows)
	}
	if got := readFile(t, m, "tracked.txt"); got != "three\n" {
		t.Fatalf("working tree changed: %q", got)
	}
	m.locked(false, func(s *store) error {
		if err := s.reclaim(); err != nil {
			return err
		}
		return s.enforceSize(1)
	})
}

func TestCheckpointConfigParsesNumericBudgets(t *testing.T) {
	m := fixture(t)
	path := filepath.Join(m.Home, "config.yaml")
	if err := os.MkdirAll(m.Home, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("checkpoints:\n  enabled: true\n  max_snapshots: 3\n  max_file_size_mb: 0\n  max_total_size_mb: 7\n"), 0600); err != nil {
		t.Fatal(err)
	}
	configured := New(m.Home, m.Dir, false)
	if !configured.Enabled || configured.MaxSnapshots != 3 || configured.MaxFile != 0 || configured.MaxTotal != 7<<20 {
		t.Fatalf("bad checkpoint configuration: %+v", configured)
	}
}
