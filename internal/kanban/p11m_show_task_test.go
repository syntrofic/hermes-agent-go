package kanban_test

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/kanban"
	_ "modernc.org/sqlite"
)

func seedShowDB(t *testing.T, dbPath string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	schema := `
CREATE TABLE tasks (
  id TEXT PRIMARY KEY, title TEXT, body TEXT, assignee TEXT, status TEXT, priority INTEGER,
  tenant TEXT, workspace_kind TEXT, workspace_path TEXT, branch_name TEXT, project_id TEXT,
  created_by TEXT, created_at INTEGER, started_at INTEGER, completed_at INTEGER, result TEXT,
  skills TEXT, max_runtime_seconds INTEGER, max_retries INTEGER, model_override TEXT,
  provider_override TEXT, session_id TEXT, workflow_template_id TEXT, current_step_key TEXT,
  completion_contract TEXT, last_failure_error TEXT
);
CREATE TABLE task_links (parent_id TEXT, child_id TEXT);
CREATE TABLE task_comments (id INTEGER PRIMARY KEY, task_id TEXT, author TEXT, body TEXT, created_at INTEGER);
CREATE TABLE task_events (id INTEGER PRIMARY KEY, task_id TEXT, kind TEXT, payload TEXT, created_at INTEGER, run_id INTEGER);
CREATE TABLE task_runs (
  id INTEGER PRIMARY KEY, task_id TEXT, profile TEXT, step_key TEXT, status TEXT, outcome TEXT,
  summary TEXT, error TEXT, metadata TEXT, worker_pid INTEGER, started_at INTEGER, ended_at INTEGER
);
`
	if _, err := db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	ts := time.Date(2026, 1, 2, 3, 4, 0, 0, time.Local).Unix()
	_, err = db.Exec(`
INSERT INTO tasks (id, title, body, assignee, status, priority, tenant, workspace_kind, workspace_path, branch_name, created_by, created_at, skills, max_retries)
VALUES ('t_show','Show Me','body text','alice','todo',3,'acme','local','/tmp/TESTONLY-ws','feat/x','bob',?, '["a","b"]', NULL);
INSERT INTO task_links (parent_id, child_id) VALUES ('t_parent','t_show'), ('t_show','t_child');
INSERT INTO task_comments (task_id, author, body, created_at) VALUES ('t_show','carol','nice',?);
INSERT INTO task_events (task_id, kind, payload, created_at, run_id) VALUES ('t_show','created','{"ok":true}',?, NULL);
INSERT INTO task_runs (id, task_id, profile, status, outcome, summary, error, metadata, worker_pid, started_at, ended_at)
VALUES (7,'t_show','dev','done','success','all good',NULL,'{"n":1}',NULL,?,?);
`, ts, ts, ts, ts, ts+10)
	if err != nil {
		t.Fatal(err)
	}
}

func TestGetTaskShowNotFoundNoCreate(t *testing.T) {
	home := p11jHome(t)
	s, ok := kanban.GetTaskShow("missing", kanban.ShowTaskOpts{})
	if ok || s != nil {
		t.Fatalf("got %#v", s)
	}
	if _, err := os.Stat(filepath.Join(home, "kanban.db")); !os.IsNotExist(err) {
		t.Fatalf("must not create db: %v", err)
	}
	out := kanban.FormatTaskShowNotFound("missing")
	if out != "no such task: missing\n" {
		t.Fatalf("%q", out)
	}
}

func TestGetTaskShowTypographyCore(t *testing.T) {
	home := p11jHome(t)
	seedShowDB(t, filepath.Join(home, "kanban.db"))
	s, ok := kanban.GetTaskShow("t_show", kanban.ShowTaskOpts{})
	if !ok {
		t.Fatal("expected task")
	}
	out := kanban.FormatTaskShow(*s)
	for _, want := range []string{
		"Task t_show: Show Me\n",
		"  status:    todo\n",
		"  assignee:  alice\n",
		"  tenant:    acme\n",
		"  workspace: local @ /tmp/TESTONLY-ws\n",
		"  branch:    feat/x\n",
		"  skills:    a, b\n",
		"  max-retries: 2 (default)\n",
		"  parents:   t_parent\n",
		"  children:  t_child\n",
		"\nBody:\nbody text\n",
		"\nLatest summary:\nall good\n",
		"Comments (1):",
		"carol: nice",
		"Events (1):",
		" created ",
		"Runs (1):",
		"#7   success      @dev",
		"→ all good",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Diagnostics") {
		t.Fatalf("diagnostics leftover must stay out: %s", out)
	}
}

func TestGetTaskShowJSON(t *testing.T) {
	home := p11jHome(t)
	seedShowDB(t, filepath.Join(home, "kanban.db"))
	s, ok := kanban.GetTaskShow("t_show", kanban.ShowTaskOpts{})
	if !ok {
		t.Fatal("expected task")
	}
	raw := kanban.FormatTaskShowJSON(*s)
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatal(err)
	}
	task, _ := m["task"].(map[string]any)
	if task["id"] != "t_show" || task["title"] != "Show Me" {
		t.Fatalf("%v", task)
	}
	parents, _ := m["parents"].([]any)
	children, _ := m["children"].([]any)
	if len(parents) != 1 || parents[0] != "t_parent" || len(children) != 1 || children[0] != "t_child" {
		t.Fatalf("parents/children %#v %#v", parents, children)
	}
	if m["latest_summary"] != "all good" {
		t.Fatalf("summary %v", m["latest_summary"])
	}
	comments, _ := m["comments"].([]any)
	events, _ := m["events"].([]any)
	runs, _ := m["runs"].([]any)
	if len(comments) != 1 || len(events) != 1 || len(runs) != 1 {
		t.Fatalf("counts c=%d e=%d r=%d", len(comments), len(events), len(runs))
	}
}

func TestGetTaskShowRunStateFilter(t *testing.T) {
	home := p11jHome(t)
	seedShowDB(t, filepath.Join(home, "kanban.db"))
	s, ok := kanban.GetTaskShow("t_show", kanban.ShowTaskOpts{StateType: "outcome", StateName: "fail"})
	if !ok {
		t.Fatal("expected task")
	}
	if len(s.Runs) != 0 {
		t.Fatalf("filtered runs %#v", s.Runs)
	}
	s2, ok := kanban.GetTaskShow("t_show", kanban.ShowTaskOpts{StateType: "outcome", StateName: "success"})
	if !ok || len(s2.Runs) != 1 {
		t.Fatalf("%v %#v", ok, s2)
	}
}

func TestValidateRunState(t *testing.T) {
	if msg := kanban.ValidateRunState("status", ""); msg == "" {
		t.Fatal("expected pair error")
	}
	if msg := kanban.ValidateRunState("", ""); msg != "" {
		t.Fatalf("%q", msg)
	}
	if msg := kanban.ValidateRunState("status", "done"); msg != "" {
		t.Fatalf("%q", msg)
	}
}

func TestGetTaskShowTaskMaxRetries(t *testing.T) {
	home := p11jHome(t)
	dbPath := filepath.Join(home, "kanban.db")
	seedTasksDB(t, dbPath, `
INSERT INTO tasks (id, title, assignee, status, priority, workspace_kind, created_at, max_retries, created_by)
VALUES ('t_mr','MR','alice','todo',1,'local',1,5,'bob');
`)
	s, ok := kanban.GetTaskShow("t_mr", kanban.ShowTaskOpts{})
	if !ok {
		t.Fatal("missing")
	}
	out := kanban.FormatTaskShow(*s)
	if !strings.Contains(out, "  max-retries: 5 (task)\n") {
		t.Fatalf("%q", out)
	}
}
