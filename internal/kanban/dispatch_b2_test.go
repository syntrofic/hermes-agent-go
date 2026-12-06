package kanban

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestResolveWorktreeFromDefaultWorkdir(t *testing.T) {
	dir := t.TempDir()
	hh := filepath.Join(dir, ".hermes")
	os.MkdirAll(hh, 0o700)
	t.Setenv("HERMES_HOME", hh)
	t.Setenv("HOME", dir)

	repo := filepath.Join(dir, "repo")
	os.MkdirAll(repo, 0o755)
	run := func(args ...string) {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	run("git", "init")
	run("git", "config", "user.email", "test@example.com")
	run("git", "config", "user.name", "test")
	os.WriteFile(filepath.Join(repo, "README"), []byte("x"), 0o644)
	run("git", "add", "README")
	run("git", "commit", "-m", "init")

	if err := os.MkdirAll(filepath.Join(hh, "kanban"), 0o755); err != nil {
		t.Fatal(err)
	}
	// default board metadata
	metaDir := BoardDir(DefaultBoard)
	os.MkdirAll(metaDir, 0o755)
	os.WriteFile(filepath.Join(metaDir, "board.json"), []byte(`{"name":"Default","default_workdir":"`+repo+`"}`), 0o644)

	task := Task{ID: "t_wt1", WorkspaceKind: "worktree"}
	path, branch, err := ResolveWorktreeWorkspace(task, DefaultBoard)
	if err != nil {
		t.Fatal(err)
	}
	if branch != "wt/t_wt1" {
		t.Fatalf("branch=%s", branch)
	}
	want := filepath.Join(repo, ".worktrees", "t_wt1")
	if path != want && filepath.Clean(path) != filepath.Clean(want) {
		// allow resolved absolute
		if filepath.Base(path) != "t_wt1" {
			t.Fatalf("path=%s want under %s", path, want)
		}
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func TestRecordTaskFailureAutoBlock(t *testing.T) {
	dir := t.TempDir()
	hh := filepath.Join(dir, ".hermes")
	os.MkdirAll(hh, 0o700)
	t.Setenv("HERMES_HOME", hh)
	t.Setenv("HOME", dir)
	db, _, err := OpenRW("")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`INSERT INTO tasks (id,title,assignee,status,priority,created_by,created_at,workspace_kind,consecutive_failures)
		VALUES ('t_fail','F','default','running',0,'user',1700000000,'scratch',1)`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO task_runs (task_id, profile, status, claim_lock, started_at)
		VALUES ('t_fail','default','running','lock',1700000000)`)
	if err != nil {
		t.Fatal(err)
	}
	var runID int64
	_ = db.QueryRow(`SELECT id FROM task_runs WHERE task_id='t_fail'`).Scan(&runID)
	_, _ = db.Exec(`UPDATE tasks SET current_run_id=?, claim_lock='lock' WHERE id='t_fail'`, runID)
	_, _ = db.Exec(`INSERT INTO task_events (task_id, kind, payload, run_id, created_at)
		VALUES ('t_fail','claimed','{"source_status":"ready"}',?,1700000000)`, runID)

	blocked, err := RecordTaskFailure(db, "t_fail", "boom", RecordTaskFailureOpts{
		Outcome: "spawn_failed", FailureLimit: 2, ReleaseClaim: true, EndRun: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !blocked {
		t.Fatalf("expected auto-block at limit 2 with prior failures=1")
	}
	var status string
	var cf int
	_ = db.QueryRow(`SELECT status, consecutive_failures FROM tasks WHERE id='t_fail'`).Scan(&status, &cf)
	if status != "blocked" || cf != 2 {
		t.Fatalf("status=%s cf=%d", status, cf)
	}
}

func TestRefuseUnresolvedModel(t *testing.T) {
	dir := t.TempDir()
	hh := filepath.Join(dir, ".hermes")
	os.MkdirAll(hh, 0o700)
	t.Setenv("HERMES_HOME", hh)
	t.Setenv("HOME", dir)
	// empty config → unresolved
	os.WriteFile(filepath.Join(hh, "config.yaml"), []byte("{}\n"), 0o644)
	task := Task{ID: "t1", Assignee: strPtr("default")}
	err := RefuseUnresolvedModel(task, dir, "")
	if err == nil {
		t.Fatal("expected refuse")
	}
	// with model.default → ok
	os.WriteFile(filepath.Join(hh, "config.yaml"), []byte("model:\n  default: TESTONLY\n"), 0o644)
	if err := RefuseUnresolvedModel(task, dir, ""); err != nil {
		t.Fatal(err)
	}
	// model_override wins even with empty config
	os.WriteFile(filepath.Join(hh, "config.yaml"), []byte("{}\n"), 0o644)
	ov := "gpt-test"
	task.ModelOverride = &ov
	if err := RefuseUnresolvedModel(task, dir, ""); err != nil {
		t.Fatal(err)
	}
}
