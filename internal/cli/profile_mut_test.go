package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Ported from tests/agent/test_checkpoint_profile_rename*.py: a rename rekeys checkpoint
// projects whose workdir lives under the profile home (ref, metadata, ledger), and leaves
// external workdirs alone.
func TestProfileRenameRekeysCheckpointProjects(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	tmp := t.TempDir()
	hh := filepath.Join(tmp, ".hermes")
	t.Setenv("HOME", tmp)
	t.Setenv("HERMES_HOME", hh)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "xdg"))
	t.Setenv("PATH", "/usr/bin:/bin")
	oldHome := filepath.Join(hh, "profiles", "a")
	wd := filepath.Join(oldHome, "work", "proj")
	ext := filepath.Join(tmp, "external")
	for _, d := range []string{wd, ext} {
		os.MkdirAll(d, 0o755)
	}
	os.WriteFile(filepath.Join(oldHome, "config.yaml"), []byte("{}\n"), 0o644)
	store := filepath.Join(oldHome, "checkpoints", "store")
	git := func(args ...string) string {
		cmd := exec.Command("git", append([]string{"--git-dir", store}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@x", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@x")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if out, err := exec.Command("git", "init", "--bare", "-q", store).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	tree := git("mktree")
	commit := func() string {
		cmd := exec.Command("git", "--git-dir", store, "commit-tree", tree, "-m", "c")
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@x", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@x")
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	oldHash, extHash := ckptProjectHash(wd), ckptProjectHash(ext)
	tip := commit()
	git("update-ref", "refs/hermes/"+oldHash, tip)
	git("update-ref", "refs/hermes/"+extHash, tip)
	os.MkdirAll(filepath.Join(store, "projects"), 0o755)
	os.MkdirAll(filepath.Join(store, "ledgers"), 0o755)
	os.MkdirAll(filepath.Join(store, "indexes"), 0o755)
	os.WriteFile(filepath.Join(store, "projects", oldHash+".json"), []byte(`{"workdir": "`+wd+`", "created_at": 1.5, "last_touch": 2.5}`), 0o644)
	os.WriteFile(filepath.Join(store, "projects", extHash+".json"), []byte(`{"workdir": "`+ext+`"}`), 0o644)
	os.WriteFile(filepath.Join(store, "ledgers", oldHash+".json"), []byte(`{"`+wd+`/f.txt": {"sha256": "x", "ts": 1}, "rel": {"ts": 2}}`), 0o644)
	os.WriteFile(filepath.Join(store, "indexes", oldHash), []byte("idx"), 0o644)

	code, so, se := run("profile", "rename", "a", "b")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, so, se)
	}
	if !strings.Contains(so, "✓ Checkpoint identity updated: 1 project(s)\n") {
		t.Fatalf("stdout %q", so)
	}
	newHome := filepath.Join(hh, "profiles", "b")
	// Official _normalize_path resolves the absolute workdir before writing
	// both the migrated metadata and its ledger keys.
	newWD, err := filepath.EvalSymlinks(filepath.Join(newHome, "work", "proj"))
	if err != nil {
		t.Fatal(err)
	}
	newHash := ckptProjectHash(newWD)
	store = filepath.Join(newHome, "checkpoints", "store")
	if got := git("rev-parse", "refs/hermes/"+newHash); got != tip {
		t.Fatalf("new ref %q want %q", got, tip)
	}
	if out, err := exec.Command("git", "--git-dir", store, "rev-parse", "--verify", "-q", "refs/hermes/"+oldHash).Output(); err == nil {
		t.Fatalf("old ref still present: %s", out)
	}
	if git("rev-parse", "refs/hermes/"+extHash) != tip {
		t.Fatal("external project ref must stay")
	}
	meta, _ := os.ReadFile(filepath.Join(store, "projects", newHash+".json"))
	if !strings.HasPrefix(string(meta), `{"workdir": "`+newWD+`", "created_at": 1.5, "last_touch": 2.5, "workdir_parent_dev": `) {
		t.Fatalf("meta %s", meta)
	}
	led, _ := os.ReadFile(filepath.Join(store, "ledgers", newHash+".json"))
	if string(led) != `{"`+newWD+`/f.txt": {"sha256": "x", "ts": 1}, "rel": {"ts": 2}}` {
		t.Fatalf("ledger %s", led)
	}
	for _, p := range []string{"projects/" + oldHash + ".json", "ledgers/" + oldHash + ".json", "indexes/" + oldHash} {
		if _, err := os.Stat(filepath.Join(store, p)); err == nil {
			t.Fatalf("%s should be gone", p)
		}
	}
	// Idempotent retry.
	code, so, _ = run("profile", "migrate-identity", "a", "b")
	if code != 0 || so != "✓ Session/routing identity migrated: a → b\n" {
		t.Fatalf("retry: %d %q", code, so)
	}
}

// A user systemd unit for the old name is removed on rename (unit pinned to this home), and a
// unit pinned to another install's home is left alone with the official notice.
func TestProfileRenameRemovesOwnedUserUnit(t *testing.T) {
	tmp := t.TempDir()
	hh := filepath.Join(tmp, ".hermes")
	xdg := filepath.Join(tmp, "xdg")
	t.Setenv("HOME", tmp)
	t.Setenv("HERMES_HOME", hh)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("PATH", "/nonexistent")
	for _, n := range []string{"a", "c"} {
		os.MkdirAll(filepath.Join(hh, "profiles", n), 0o755)
		os.WriteFile(filepath.Join(hh, "profiles", n, "config.yaml"), []byte("{}\n"), 0o644)
	}
	units := filepath.Join(xdg, "systemd", "user")
	os.MkdirAll(units, 0o755)
	own := filepath.Join(units, "hermes-gateway-a.service")
	os.WriteFile(own, []byte("[Service]\nEnvironment=\"HERMES_HOME="+filepath.Join(hh, "profiles", "a")+"\"\n"), 0o644)
	foreign := filepath.Join(units, "hermes-gateway-c.service")
	os.WriteFile(foreign, []byte("[Service]\nEnvironment=HERMES_HOME=/elsewhere/profiles/c\n"), 0o644)

	code, so, _ := run("profile", "rename", "a", "a2")
	if code != 0 || !strings.HasPrefix(so, "✓ Service hermes-gateway-a removed\n✓ Renamed a → a2\n") {
		t.Fatalf("%d %q", code, so)
	}
	if !strings.Contains(so, "⚠ The gateway service was removed. Reinstall it with: hermes -p a2 gateway install\n") {
		t.Fatalf("missing reinstall hint: %q", so)
	}
	if _, err := os.Stat(own); err == nil {
		t.Fatal("owned unit should be removed")
	}
	code, so, _ = run("profile", "rename", "c", "c2")
	want := "↷ " + foreign + " runs HERMES_HOME=/elsewhere/profiles/c, not " + filepath.Join(hh, "profiles", "c") + ": another install's service, left alone\n"
	if code != 0 || !strings.HasPrefix(so, want) {
		t.Fatalf("%d %q", code, so)
	}
	if _, err := os.Stat(foreign); err != nil {
		t.Fatal("foreign unit must stay")
	}
}

// delete stops backends bound to the profile (by HERMES_HOME or -p) and leaves others alone,
// like profiles._stop_profile_backends.
func TestProfileDeleteStopsBoundBackends(t *testing.T) {
	if os.Getenv("HERMES_TEST_PROFILE_BACKEND") == "1" {
		time.Sleep(30 * time.Second)
		return
	}
	tmp := t.TempDir()
	hh := filepath.Join(tmp, ".hermes")
	t.Setenv("HOME", tmp)
	t.Setenv("HERMES_HOME", hh)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "xdg"))
	profile := "victim-" + strconv.Itoa(os.Getpid())
	dir := filepath.Join(hh, "profiles", profile)
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("{}\n"), 0o644)
	spawn := func(env string, extra ...string) *exec.Cmd {
		// macOS hides the environment of protected binaries such as /bin/bash.
		// Run our own executable as a stand-in for the user-installed backend.
		cmd := exec.Command(os.Args[0], "-test.run=^TestProfileDeleteStopsBoundBackends$", "--")
		cmd.Args[0] = "hermes-test"
		cmd.Args = append(cmd.Args, extra...)
		cmd.Env = append(os.Environ(), "HERMES_TEST_PROFILE_BACKEND=1", env)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
		return cmd
	}
	byHome := spawn("HERMES_HOME="+dir, "serve")
	byFlag := spawn("HERMES_HOME=/elsewhere", "gateway", "-p", strings.ToUpper(profile))
	other := spawn("HERMES_HOME=/elsewhere", "serve")
	chat := spawn("HERMES_HOME="+dir, "chat")
	time.Sleep(200 * time.Millisecond)
	got := map[int]bool{}
	for _, p := range profileBoundBackendPIDs(profile, dir) {
		got[p] = true
	}
	if !got[byHome.Process.Pid] || !got[byFlag.Process.Pid] || got[other.Process.Pid] || got[chat.Process.Pid] {
		t.Fatalf("bound pids %v (home %d flag %d other %d chat %d)", got, byHome.Process.Pid, byFlag.Process.Pid, other.Process.Pid, chat.Process.Pid)
	}
	code, so, _ := run("profile", "delete", profile, "-y")
	if code != 0 || !strings.Contains(so, "✓ Stopped 2 profile backend process(es)\n") {
		t.Fatalf("%d %q", code, so)
	}
}
