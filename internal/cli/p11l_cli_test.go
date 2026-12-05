package cli

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func p11lHome(t *testing.T) string {
	t.Helper()
	home := oneshotHome(t)
	t.Setenv("OPENAI_API_KEY", "")
	os.Unsetenv("OPENAI_API_KEY")
	t.Setenv("HERMES_KANBAN_HOME", "")
	os.Unsetenv("HERMES_KANBAN_HOME")
	t.Setenv("HERMES_KANBAN_BOARD", "")
	os.Unsetenv("HERMES_KANBAN_BOARD")
	return home
}

func seedCLIKanban(t *testing.T, home string) {
	t.Helper()
	dbPath := filepath.Join(home, "kanban.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE tasks (
  id TEXT PRIMARY KEY, title TEXT, body TEXT, assignee TEXT, status TEXT, priority INTEGER,
  tenant TEXT, workspace_kind TEXT, workspace_path TEXT, branch_name TEXT, project_id TEXT,
  created_by TEXT, created_at INTEGER, started_at INTEGER, completed_at INTEGER, result TEXT,
  skills TEXT, max_runtime_seconds INTEGER, max_retries INTEGER, model_override TEXT,
  provider_override TEXT, session_id TEXT, workflow_template_id TEXT, current_step_key TEXT,
  completion_contract TEXT, last_failure_error TEXT
);
INSERT INTO tasks (id, title, assignee, status, priority, workspace_kind, created_at) VALUES
 ('t_cli','CLI Task','dev','todo',2,'local',1);`)
	if err != nil {
		t.Fatal(err)
	}
}

func TestKanbanListEmptyNoCreate(t *testing.T) {
	home := p11lHome(t)
	code, so, se := run("kanban", "list")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	if so != "(no matching tasks)\n" {
		t.Fatalf("%q", so)
	}
	if _, err := os.Stat(filepath.Join(home, "kanban.db")); !os.IsNotExist(err) {
		t.Fatalf("created db: %v", err)
	}
}

func TestKanbanListAndLs(t *testing.T) {
	home := p11lHome(t)
	seedCLIKanban(t, home)
	code, so, se := run("kanban", "list")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	if !strings.Contains(so, "◻ t_cli  todo      dev") || !strings.Contains(so, "CLI Task") {
		t.Fatalf("%q", so)
	}
	code, so2, se := run("kanban", "ls", "--json")
	if code != 0 || se != "" {
		t.Fatalf("ls exit %d stderr=%q", code, se)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(so2), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0]["id"] != "t_cli" {
		t.Fatalf("%v", rows)
	}
	code, so3, se := run("kanban", "list", "--status", "done")
	if code != 0 || se != "" || so3 != "(no matching tasks)\n" {
		t.Fatalf("status filter exit %d stderr=%q out=%q", code, se, so3)
	}
	// boards list/show still work
	code, _, se = run("kanban", "boards", "list")
	if code != 0 || se != "" {
		t.Fatalf("boards list drifted")
	}
	code, _, se = run("kanban", "boards", "show")
	if code != 0 || se != "" {
		t.Fatalf("boards show drifted")
	}
}

func TestKanbanCreateStillUnimplemented(t *testing.T) {
	p11lHome(t)
	code, so, se := run("kanban", "create", "x")
	if code != 70 || so != "" || !strings.Contains(se, "not implemented yet") {
		t.Fatalf("exit %d stdout=%q stderr=%q", code, so, se)
	}
}
