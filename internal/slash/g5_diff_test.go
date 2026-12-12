package slash

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestTerminalDiffMatchOfficial(t *testing.T) {
	home, repo := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HERMES_HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, key := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_CONFIG_COUNT", "GIT_OBJECT_DIRECTORY"} {
		t.Setenv(key, "")
		os.Unsetenv(key)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if b, e := cmd.CombinedOutput(); e != nil {
			t.Fatal(args, e, string(b))
		}
	}
	write := func(path, s string) {
		if e := os.WriteFile(filepath.Join(repo, path), []byte(s), 0644); e != nil {
			t.Fatal(e)
		}
	}
	git("init", "-q", "-b", "main")
	write("tracked.txt", "before\n")
	write("staged.txt", "before\n")
	git("add", "-A")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "Initial")
	git("switch", "-qc", "topic")
	write("tracked.txt", "after\n")
	write("staged.txt", "staged\nsecond\n")
	git("add", "staged.txt")
	write("new file.txt", "one\ntwo")
	b, e := os.ReadFile("testdata/working_diff.json")
	if e != nil {
		t.Fatal(e)
	}
	var cases map[string]string
	if e := json.Unmarshal(b, &cases); e != nil || len(cases) != 9 {
		t.Fatal(e)
	}
	env := &Env{CLI: true, LocalDiff: true, WorkingDir: repo}
	for cmd, want := range cases {
		if got := Dispatch(cmd, env).Output; got != want {
			t.Errorf("%s got %q want %q", cmd, got, want)
		}
	}
	write("tracked.txt", strings.Repeat("line\n", 450))
	if got := Dispatch("/diff", env).Output; !strings.Contains(got, "more lines — run /diff --stat") {
		t.Fatal("diff did not truncate")
	}
	env.LocalDiff = false
	if got := Dispatch("/diff", env).Output; strings.Contains(got, "tracked.txt") {
		t.Fatal("non-local diff")
	}
}
