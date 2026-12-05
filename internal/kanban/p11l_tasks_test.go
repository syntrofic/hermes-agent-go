package kanban_test

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/kanban"
	_ "modernc.org/sqlite"
)

func seedTasksDB(t *testing.T, dbPath string, inserts string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	schema := `CREATE TABLE tasks (
  id TEXT PRIMARY KEY, title TEXT, body TEXT, assignee TEXT, status TEXT, priority INTEGER,
  tenant TEXT, workspace_kind TEXT, workspace_path TEXT, branch_name TEXT, project_id TEXT,
  created_by TEXT, created_at INTEGER, started_at INTEGER, completed_at INTEGER, result TEXT,
  skills TEXT, max_runtime_seconds INTEGER, max_retries INTEGER, model_override TEXT,
  provider_override TEXT, session_id TEXT, workflow_template_id TEXT, current_step_key TEXT,
  completion_contract TEXT, last_failure_error TEXT
);`
	if _, err := db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	if inserts != "" {
		if _, err := db.Exec(inserts); err != nil {
			t.Fatal(err)
		}
	}
}

func TestListTasksMissingDBEmpty(t *testing.T) {
	p11jHome(t)
	tasks, err := kanban.ListTasks(kanban.ListTaskOpts{})
	if err != nil || len(tasks) != 0 {
		t.Fatalf("%v %#v", err, tasks)
	}
	out := kanban.FormatTaskList(tasks, kanban.ListTaskOpts{})
	if out != "(no matching tasks)\n" {
		t.Fatalf("%q", out)
	}
	home := os.Getenv("HERMES_HOME")
	if _, err := os.Stat(filepath.Join(home, "kanban.db")); !os.IsNotExist(err) {
		t.Fatalf("must not create db: %v", err)
	}
}

func TestListTasksTypographyAndFilters(t *testing.T) {
	home := p11jHome(t)
	dbPath := filepath.Join(home, "kanban.db")
	seedTasksDB(t, dbPath, `
INSERT INTO tasks (id, title, body, assignee, status, priority, tenant, workspace_kind, created_at) VALUES
 ('t_aaa','First',NULL,'alice','todo',10,NULL,'local',1),
 ('t_bbb','Second',NULL,NULL,'done',5,'acme','local',2),
 ('t_ccc','Archived',NULL,'bob','archived',1,NULL,'local',3);
`)
	tasks, err := kanban.ListTasks(kanban.ListTaskOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 2 {
		t.Fatalf("archived should hide: %#v", tasks)
	}
	out := kanban.FormatTaskList(tasks, kanban.ListTaskOpts{})
	if !strings.Contains(out, "◻ t_aaa  todo      alice") {
		t.Fatalf("todo line %q", out)
	}
	if !strings.Contains(out, "✓ t_bbb  done      (unassigned)         [acme]  Second") {
		t.Fatalf("done line %q", out)
	}
	if strings.Contains(out, "t_ccc") {
		t.Fatalf("archived leaked %q", out)
	}

	filtered, err := kanban.ListTasks(kanban.ListTaskOpts{Status: "todo"})
	if err != nil || len(filtered) != 1 || filtered[0].ID != "t_aaa" {
		t.Fatalf("%v %#v", err, filtered)
	}
	all, err := kanban.ListTasks(kanban.ListTaskOpts{Archived: true})
	if err != nil || len(all) != 3 {
		t.Fatalf("%v %#v", err, all)
	}
}

func TestListTasksJSON(t *testing.T) {
	home := p11jHome(t)
	seedTasksDB(t, filepath.Join(home, "kanban.db"), `
INSERT INTO tasks (id, title, assignee, status, priority, workspace_kind, created_at, skills) VALUES
 ('t_json','JSON Task','carol','ready',1,'local',1,'["a"]');
`)
	tasks, err := kanban.ListTasks(kanban.ListTaskOpts{JSON: true})
	if err != nil || len(tasks) != 1 {
		t.Fatalf("%v %#v", err, tasks)
	}
	out := kanban.FormatTaskList(tasks, kanban.ListTaskOpts{JSON: true})
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatal(err)
	}
	if rows[0]["id"] != "t_json" || rows[0]["status"] != "ready" {
		t.Fatalf("%v", rows[0])
	}
}

func TestListTasksMultiBoardHeader(t *testing.T) {
	home := p11jHome(t)
	writeBoard(t, home, "testonly-other", "Other", false)
	seedTasksDB(t, filepath.Join(home, "kanban.db"), "")
	out := kanban.FormatTaskList(nil, kanban.ListTaskOpts{})
	if !strings.Contains(out, "Board: default (1 other board — `hermes kanban boards list`)") {
		t.Fatalf("%q", out)
	}
	if !strings.Contains(out, "(no matching tasks)") {
		t.Fatalf("%q", out)
	}
}

func TestListTasksAssigneeFilter(t *testing.T) {
	home := p11jHome(t)
	seedTasksDB(t, filepath.Join(home, "kanban.db"), `
INSERT INTO tasks (id, title, assignee, status, priority, workspace_kind, created_at) VALUES
 ('t1','A','alice','todo',1,'local',1),
 ('t2','B','bob','todo',1,'local',2);
`)
	tasks, err := kanban.ListTasks(kanban.ListTaskOpts{Assignee: "Alice"})
	if err != nil || len(tasks) != 1 || tasks[0].ID != "t1" {
		t.Fatalf("canonical lower: %v %#v", err, tasks)
	}
	t.Setenv("HERMES_PROFILE", "bob")
	mine, err := kanban.ListTasks(kanban.ListTaskOpts{Mine: true})
	if err != nil || len(mine) != 1 || mine[0].ID != "t2" {
		t.Fatalf("mine: %v %#v", err, mine)
	}
}
