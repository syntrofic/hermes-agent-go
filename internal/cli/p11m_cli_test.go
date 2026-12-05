package cli

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func p11mHome(t *testing.T) string {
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

func seedCLIShow(t *testing.T, home string) {
	t.Helper()
	dbPath := filepath.Join(home, "kanban.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ts := time.Date(2026, 6, 1, 12, 0, 0, 0, time.Local).Unix()
	_, err = db.Exec(`
CREATE TABLE tasks (
  id TEXT PRIMARY KEY, title TEXT, body TEXT, assignee TEXT, status TEXT, priority INTEGER,
  tenant TEXT, workspace_kind TEXT, workspace_path TEXT, branch_name TEXT, project_id TEXT,
  created_by TEXT, created_at INTEGER, started_at INTEGER, completed_at INTEGER, result TEXT,
  skills TEXT, max_runtime_seconds INTEGER, max_retries INTEGER, model_override TEXT,
  provider_override TEXT, session_id TEXT, workflow_template_id TEXT, current_step_key TEXT,
  completion_contract TEXT, last_failure_error TEXT
);
INSERT INTO tasks (id, title, body, assignee, status, priority, workspace_kind, created_by, created_at)
VALUES ('t_cli_show','CLI Show','hello','dev','todo',1,'local','user',?);
`, ts)
	if err != nil {
		t.Fatal(err)
	}
}

func TestKanbanShowNotFoundNoCreate(t *testing.T) {
	home := p11mHome(t)
	code, so, se := run("kanban", "show", "TESTONLY-missing")
	if code != 1 || so != "" {
		t.Fatalf("exit %d stdout=%q stderr=%q", code, so, se)
	}
	if se != "no such task: TESTONLY-missing\n" {
		t.Fatalf("stderr %q", se)
	}
	if _, err := os.Stat(filepath.Join(home, "kanban.db")); !os.IsNotExist(err) {
		t.Fatalf("created db: %v", err)
	}
}

func TestKanbanShowTypographyAndJSON(t *testing.T) {
	home := p11mHome(t)
	seedCLIShow(t, home)
	code, so, se := run("kanban", "show", "t_cli_show")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	for _, want := range []string{
		"Task t_cli_show: CLI Show\n",
		"  status:    todo\n",
		"  assignee:  dev\n",
		"  workspace: local\n",
		"  max-retries: 2 (default)\n",
		"\nBody:\nhello\n",
	} {
		if !strings.Contains(so, want) {
			t.Fatalf("missing %q in %q", want, so)
		}
	}

	code, so, se = run("kanban", "show", "--json", "t_cli_show")
	if code != 0 || se != "" {
		t.Fatalf("json exit %d stderr=%q", code, se)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(so), &m); err != nil {
		t.Fatal(err)
	}
	task, _ := m["task"].(map[string]any)
	if task["id"] != "t_cli_show" {
		t.Fatalf("%v", task)
	}
	if _, err := os.Stat(filepath.Join(home, "kanban", "current")); !os.IsNotExist(err) {
		t.Fatalf("must not create current: %v", err)
	}
}

func TestKanbanShowStatePairRequired(t *testing.T) {
	p11mHome(t)
	code, so, se := run("kanban", "show", "t_x", "--state-type", "status")
	if code != 2 || so != "" {
		t.Fatalf("exit %d stdout=%q stderr=%q", code, so, se)
	}
	if !strings.Contains(se, "pass both --state-type and --state-name") {
		t.Fatalf("%q", se)
	}
}

func TestKanbanShowDistinctFromBoardsShow(t *testing.T) {
	home := p11mHome(t)
	seedCLIShow(t, home)
	code, so, se := run("kanban", "boards", "show")
	if code != 0 || se != "" {
		t.Fatalf("boards show exit %d stderr=%q", code, se)
	}
	if !strings.Contains(so, "Board:") && !strings.Contains(so, "default") {
		// FormatShow prints board identity; must not look like task show.
		t.Fatalf("boards show unexpected %q", so)
	}
	if strings.Contains(so, "Task t_cli_show:") {
		t.Fatalf("boards show leaked task show: %q", so)
	}
	code, so2, se := run("kanban", "show", "t_cli_show")
	if code != 0 || se != "" || !strings.Contains(so2, "Task t_cli_show:") {
		t.Fatalf("task show exit %d stderr=%q so=%q", code, se, so2)
	}
}
