package kanban

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

func TestWorkerIdentityAcrossClaims(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("HERMES_HOME", filepath.Join(h, ".hermes"))
	db, _, err := OpenRW("")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`INSERT INTO tasks(id,title,status,created_at) VALUES('t1','example','ready',0)`)
	if err != nil {
		t.Fatal(err)
	}
	lock := claimerID()
	if _, ok, err := ClaimTask(db, "t1", 60, lock); !ok || err != nil {
		t.Fatalf("claim %t %v", ok, err)
	}
	run := currentRunID(db, "t1")
	if run == nil {
		t.Fatal("no active run")
	}
	wrong := lock + ":recycled"
	pid := os.Getpid()
	if err := SetWorkerPID(db, "t1", pid, run, &wrong); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM tasks WHERE worker_pid IS NOT NULL").Scan(&count); err != nil || count != 0 {
		t.Fatalf("foreign claim changed: %d %v", count, err)
	}
	if err := SetWorkerPID(db, "t1", pid, run, &lock); err != nil {
		t.Fatal(err)
	}
	if err := SetWorkerPID(db, "t1", 99999999, run, &lock); err != nil {
		t.Fatal(err)
	}
	var id int
	var started, runStarted string
	if err := db.QueryRow(`SELECT t.worker_pid,t.worker_started_at,r.worker_started_at FROM tasks t JOIN task_runs r ON t.current_run_id=r.id WHERE t.id='t1'`).Scan(&id, &started, &runStarted); err != nil {
		t.Fatal(err)
	}
	if id != pid || started != runStarted || started == UnverifiedWorkerFingerprint || !workerAlive(id, started) {
		t.Fatalf("pid=%d start=%q run=%q", id, started, runStarted)
	}
	if workerAlive(id, "previous-boot"+started) || workerAlive(pid, "invalid") {
		t.Fatal("recycled PID treated as current")
	}
	n, err := proc.ProcessStartTime(pid)
	if err != nil || !workerAlive(id, int64(n)) || workerAlive(id, int64(n)+1) {
		t.Fatalf("legacy PID start %d: %v", n, err)
	}
	if !workerAlive(id, nil) || !workerAlive(id, UnverifiedWorkerFingerprint) {
		t.Fatal("live PID lost without identity proof")
	}
	if err := db.QueryRow("SELECT count(*) FROM task_events WHERE kind='spawned' AND run_id=? AND json_extract(payload,'$.started_at')=?", *run, started).Scan(&count); err != nil || count != 2 {
		t.Fatalf("events: %d %v", count, err)
	}
}
