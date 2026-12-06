package kanban

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDecomposeTaskMockFanout(t *testing.T) {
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
	_, err = db.Exec(`INSERT INTO tasks (id,title,body,assignee,status,priority,created_by,created_at,workspace_kind)
		VALUES ('t_root','Big idea','do many things','default','triage',0,'user',1700000000,'scratch')`)
	if err != nil {
		t.Fatal(err)
	}
	call := func(ctx context.Context, task, system, user string, maxTokens int, timeout time.Duration) (string, error) {
		return `{
			"fanout": true,
			"rationale": "two parallel pieces",
			"tasks": [
				{"title": "Part A", "body": "do A", "assignee": null, "parents": []},
				{"title": "Part B", "body": "do B", "assignee": null, "parents": []}
			]
		}`, nil
	}
	out := DecomposeTask(db, "t_root", "tester", call, time.Second)
	if !out.OK || !out.Fanout || len(out.ChildIDs) != 2 {
		t.Fatalf("%+v", out)
	}
	var status string
	if err := db.QueryRow(`SELECT status FROM tasks WHERE id='t_root'`).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "todo" && status != "ready" {
		t.Fatalf("root status=%s", status)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id='t_root' AND kind='decomposed'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("decomposed event n=%d err=%v", n, err)
	}
	// repeat refuse
	out2 := DecomposeTask(db, "t_root", "tester", call, time.Second)
	if out2.OK {
		t.Fatalf("expected refuse after decompose: %+v", out2)
	}
}

func TestDecomposeTaskMockSingle(t *testing.T) {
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
		VALUES ('t_one','One thing',NULL,'triage',0,'user',1700000000,'scratch')`)
	if err != nil {
		t.Fatal(err)
	}
	call := func(ctx context.Context, task, system, user string, maxTokens int, timeout time.Duration) (string, error) {
		return `{"fanout": false, "rationale": "atomic", "title": "Do one thing", "body": "spec"}`, nil
	}
	out := DecomposeTask(db, "t_one", "tester", call, time.Second)
	if !out.OK || out.Fanout || out.NewTitle == nil || *out.NewTitle != "Do one thing" {
		t.Fatalf("%+v", out)
	}
	var status, title string
	var body sql.NullString
	if err := db.QueryRow(`SELECT status, title, body FROM tasks WHERE id='t_one'`).Scan(&status, &title, &body); err != nil {
		t.Fatal(err)
	}
	if status != "todo" && status != "ready" {
		t.Fatalf("status=%s", status)
	}
	if title != "Do one thing" {
		t.Fatalf("title=%s", title)
	}
}
