package kanban

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSpecifyTaskMockLLM(t *testing.T) {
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
	_, err = db.Exec(`INSERT INTO tasks (id,title,body,status,priority,created_by,created_at,workspace_kind)
		VALUES ('t1','Rough',NULL,'triage',0,'user',1700000000,'scratch')`)
	if err != nil {
		t.Fatal(err)
	}
	call := func(ctx context.Context, task, system, user string, maxTokens int, timeout time.Duration) (string, error) {
		return `{"title":"Do the thing","body":"**Goal**\nShip it.\n"}`, nil
	}
	out := SpecifyTask(db, "t1", "tester", call, time.Second)
	if !out.OK || out.NewTitle == nil || *out.NewTitle != "Do the thing" {
		t.Fatalf("%+v", out)
	}
	var status, title string
	var body sql.NullString
	if err := db.QueryRow(`SELECT status, title, body FROM tasks WHERE id='t1'`).Scan(&status, &title, &body); err != nil {
		t.Fatal(err)
	}
	if status != "todo" && status != "ready" {
		t.Fatalf("status=%s", status)
	}
	if title != "Do the thing" {
		t.Fatalf("title=%s", title)
	}
}
