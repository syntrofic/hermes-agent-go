package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func ckptTestHome(t *testing.T) (hh string) {
	t.Helper()
	h := t.TempDir()
	hh = filepath.Join(h, ".hermes")
	t.Setenv("HOME", h)
	t.Setenv("HERMES_HOME", hh)
	os.MkdirAll(filepath.Join(hh, "checkpoints"), 0o755)
	return hh
}

// A store lock held by another process is a counted error, nothing is touched
// (maintenance.prune_checkpoints: PruneError("checkpoint store is busy")).
func TestCheckpointsPruneBusyLock(t *testing.T) {
	hh := ckptTestHome(t)
	os.MkdirAll(filepath.Join(hh, "checkpoints", "legacy-old"), 0o755)
	old := time.Now().Add(-30 * 24 * time.Hour)
	os.Chtimes(filepath.Join(hh, "checkpoints", "legacy-old"), old, old)
	f, err := os.OpenFile(filepath.Join(hh, ".checkpoints.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	code, out, _ := run("checkpoints", "prune", "-f")
	if code != 0 || !strings.Contains(out, "Errors:          1\n") || !strings.Contains(out, "Deleted stale:   0\n") {
		t.Fatalf("code %d out %q", code, out)
	}
	if _, err := os.Stat(filepath.Join(hh, "checkpoints", "legacy-old")); err != nil {
		t.Fatal("legacy archive removed under a busy lock")
	}
}

// The orphan allowlist binds deletion to the confirmed preview: an empty allowlist
// never authorizes an orphan found by the later rescan; nil (--force) deletes it.
func TestCheckpointsPruneAllowlistBindsPreview(t *testing.T) {
	hh := ckptTestHome(t)
	store := filepath.Join(hh, "checkpoints", "store")
	env := append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=t",
		"GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	sh := func(s string) {
		cmd := exec.Command("sh", "-c", s)
		cmd.Dir, cmd.Env = hh, env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v %s", s, err, out)
		}
	}
	sh("git init -q --bare --template= checkpoints/store && mkdir -p checkpoints/store/projects work/sib")
	sh("cd checkpoints/store && t=$(git mktree </dev/null) && git update-ref refs/hermes/p1 $(echo a | git commit-tree $t)")
	var st syscall.Stat_t
	syscall.Stat(filepath.Join(hh, "work"), &st)
	os.WriteFile(filepath.Join(store, "projects", "p1.json"), []byte(fmt.Sprintf(
		`{"workdir": %q, "last_touch": %d, "workdir_parent_dev": %d, "workdir_parent_ino": %d}`,
		filepath.Join(hh, "work", "gone"), time.Now().Unix(), st.Dev, st.Ino)), 0o644)
	if r := pruneCheckpoints(7, true, 500, map[string]bool{}); r.DeletedOrphan != 0 || r.Errors != 0 {
		t.Fatalf("empty allowlist deleted: %+v", r)
	}
	if r := pruneCheckpoints(7, true, 500, nil); r.DeletedOrphan != 1 || r.Errors != 0 {
		t.Fatalf("nil allowlist: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(store, "projects", "p1.json")); err == nil {
		t.Fatal("metadata kept")
	}
}

// --keep-orphans never prompts even when orphans exist (test_keep_orphans_skips_prompt).
func TestCheckpointsPruneKeepOrphansSkipsPrompt(t *testing.T) {
	hh := ckptTestHome(t)
	d := filepath.Join(hh, "checkpoints", "deadbeefcafebabe")
	os.MkdirAll(d, 0o755)
	os.WriteFile(filepath.Join(d, "HEAD"), []byte("ref: refs/heads/master\n"), 0o644)
	os.WriteFile(filepath.Join(d, "HERMES_WORKDIR"), []byte("/gone/pre-v2-project"), 0o644)
	code, out, _ := run("checkpoints", "prune", "--keep-orphans")
	if code != 0 || strings.Contains(out, "[y/N]") || !strings.Contains(out, "delete_orphans:    False") {
		t.Fatalf("code %d out %q", code, out)
	}
}

// clear_stale_tmp_packs: only aged tmp_* debris goes, and nothing while a git process may run.
func TestClearStaleTmpPacks(t *testing.T) {
	repo := t.TempDir()
	pack := filepath.Join(repo, "objects", "pack")
	graphs := filepath.Join(repo, "objects", "info", "commit-graphs")
	os.MkdirAll(pack, 0o755)
	os.MkdirAll(graphs, 0o755)
	old := time.Now().Add(-time.Hour)
	for _, p := range []string{filepath.Join(pack, "tmp_pack_a"), filepath.Join(pack, ".tmp-b"), filepath.Join(graphs, "tmp_graph_c"),
		filepath.Join(pack, "pack-keep.pack"), filepath.Join(pack, "tmp_idx_new")} {
		os.WriteFile(p, []byte("x"), 0o644)
		if !strings.HasSuffix(p, "_new") {
			os.Chtimes(p, old, old)
		}
	}
	prev := gitProcRunning
	defer func() { gitProcRunning = prev }()
	gitProcRunning = func() bool { return true }
	if got := clearStaleTmpPacks(repo); len(got) != 0 {
		t.Fatalf("swept while git runs: %v", got)
	}
	gitProcRunning = func() bool { return false }
	if got := clearStaleTmpPacks(repo); len(got) != 3 {
		t.Fatalf("removed %v", got)
	}
	for _, keep := range []string{"pack-keep.pack", "tmp_idx_new"} {
		if _, err := os.Stat(filepath.Join(pack, keep)); err != nil {
			t.Fatalf("%s removed", keep)
		}
	}
	if !isGitProgram(`C:\Git\bin\GIT.EXE`) || !isGitProgram("/usr/lib/git-core/git-commit") || isGitProgram("gitk") {
		t.Fatal("isGitProgram")
	}
}
