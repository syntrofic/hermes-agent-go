package kanban

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestDispatchSpawnMockAndRespawnGuard(t *testing.T) {
	dir := t.TempDir()
	hh := filepath.Join(dir, ".hermes")
	os.MkdirAll(hh, 0o700)
	t.Setenv("HERMES_HOME", hh)
	t.Setenv("HOME", dir)
	if err := os.WriteFile(filepath.Join(hh, "config.yaml"), []byte("model:\n  default: TESTONLY\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	db, _, err := OpenRW("")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	now := int64(1700000000)
	prev := nowUnix
	nowUnix = func() int64 { return now }
	t.Cleanup(func() { nowUnix = prev })

	_, err = db.Exec(`INSERT INTO tasks (id,title,assignee,status,priority,created_by,created_at,workspace_kind)
		VALUES ('t_ready','R','default','ready',0,'user',?, 'scratch')`, now)
	if err != nil {
		t.Fatal(err)
	}

	spawned := 0
	res, err := DispatchOnce(db, DispatchOnceOpts{
		Spawn: func(task Task, workspace string) (int, error) {
			spawned++
			if workspace == "" {
				t.Fatalf("empty workspace")
			}
			return 4242, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if spawned != 1 || len(res.Spawned) != 1 {
		t.Fatalf("spawned=%d res=%+v", spawned, res)
	}
	var status string
	var wpid sql.NullInt64
	if err := db.QueryRow(`SELECT status, worker_pid FROM tasks WHERE id='t_ready'`).Scan(&status, &wpid); err != nil {
		t.Fatal(err)
	}
	if status != "running" || !wpid.Valid || wpid.Int64 != 4242 {
		t.Fatalf("status=%s pid=%v", status, wpid)
	}

	_, _ = db.Exec(`UPDATE tasks SET status='ready', claim_lock=NULL, claim_expires=NULL, worker_pid=NULL, current_run_id=NULL WHERE id='t_ready'`)
	_, err = db.Exec(`INSERT INTO task_runs (task_id, profile, status, outcome, started_at, ended_at)
		VALUES ('t_ready','default','completed','completed',?,?)`, now-10, now-5)
	if err != nil {
		t.Fatal(err)
	}
	spawned = 0
	res, err = DispatchOnce(db, DispatchOnceOpts{
		Spawn: func(task Task, workspace string) (int, error) {
			spawned++
			return 1, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if spawned != 0 || len(res.RespawnGuarded) != 1 || res.RespawnGuarded[0].Reason != "recent_success" {
		t.Fatalf("expected recent_success guard: spawned=%d %+v", spawned, res)
	}
}
