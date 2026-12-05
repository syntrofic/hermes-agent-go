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

func p11nHome(t *testing.T) string {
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

func seedCLIDiag(t *testing.T, home string, now int64) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(home, "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`
CREATE TABLE tasks (
  id TEXT PRIMARY KEY, title TEXT, body TEXT, assignee TEXT, status TEXT, priority INTEGER,
  tenant TEXT, workspace_kind TEXT, workspace_path TEXT, branch_name TEXT, project_id TEXT,
  created_by TEXT, created_at INTEGER, started_at INTEGER, completed_at INTEGER, result TEXT,
  skills TEXT, max_runtime_seconds INTEGER, max_retries INTEGER, model_override TEXT,
  provider_override TEXT, session_id TEXT, workflow_template_id TEXT, current_step_key TEXT,
  completion_contract TEXT, last_failure_error TEXT,
  consecutive_failures INTEGER NOT NULL DEFAULT 0, claim_lock TEXT, claim_expires INTEGER,
  last_heartbeat_at INTEGER, worker_pid INTEGER, worker_started_at TEXT, current_run_id INTEGER
);
CREATE TABLE task_links (parent_id TEXT, child_id TEXT);
CREATE TABLE task_events (id INTEGER PRIMARY KEY, task_id TEXT, kind TEXT, payload TEXT, created_at INTEGER, run_id INTEGER);
CREATE TABLE task_runs (
  id INTEGER PRIMARY KEY, task_id TEXT, profile TEXT, step_key TEXT, status TEXT, outcome TEXT,
  summary TEXT, error TEXT, metadata TEXT, worker_pid INTEGER, started_at INTEGER, ended_at INTEGER
);
INSERT INTO tasks (id, title, assignee, status, priority, workspace_kind, created_at)
VALUES ('t_diag','Blocked Card','dev','blocked',1,'local',?);`, now-10)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO task_events (task_id, kind, payload, created_at) VALUES ('t_diag','blocked','{"reason":"TESTONLY"}',?)`, now-48*3600)
	if err != nil {
		t.Fatal(err)
	}
}

func TestKanbanDiagnosticsEmptyNoCreate(t *testing.T) {
	home := p11nHome(t)
	code, so, se := run("kanban", "diagnostics")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	if !strings.Contains(so, "kanban.dispatch_profiles: any") || !strings.Contains(so, "No active diagnostics on this board.") {
		t.Fatalf("%q", so)
	}
	if _, err := os.Stat(filepath.Join(home, "kanban.db")); !os.IsNotExist(err) {
		t.Fatalf("created: %v", err)
	}
}

func TestKanbanDiagnosticsTypographyAndDiagAlias(t *testing.T) {
	home := p11nHome(t)
	now := time.Now().Unix()
	seedCLIDiag(t, home, now)
	code, so, se := run("kanban", "diagnostics")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	for _, want := range []string{
		"kanban.dispatch_profiles: any",
		"active diagnostic(s) across 1 task(s)",
		"t_diag",
		"stuck_in_blocked:",
		"⚠ [warning]",
	} {
		if !strings.Contains(so, want) {
			t.Fatalf("missing %q in %s", want, so)
		}
	}
	code, so2, se := run("kanban", "diag", "--json")
	if code != 0 || se != "" {
		t.Fatalf("diag alias exit %d stderr=%q", code, se)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(so2), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) < 2 {
		t.Fatalf("%v", rows)
	}
	if rows[len(rows)-1]["dispatch_profiles"] != "any" {
		t.Fatalf("%v", rows[len(rows)-1])
	}
}

func TestKanbanDiagnosticsTaskNotFound(t *testing.T) {
	p11nHome(t)
	code, so, se := run("kanban", "diagnostics", "--task", "TESTONLY-missing")
	if code != 1 || so != "" {
		t.Fatalf("exit %d stdout=%q stderr=%q", code, so, se)
	}
	if se != "no such task: TESTONLY-missing\n" {
		t.Fatalf("%q", se)
	}
}

func TestKanbanDiagnosticsDoesNotBreakShow(t *testing.T) {
	home := p11nHome(t)
	now := time.Now().Unix()
	seedCLIDiag(t, home, now)
	code, so, se := run("kanban", "show", "t_diag")
	if code != 0 || se != "" || !strings.Contains(so, "Task t_diag:") {
		t.Fatalf("show exit %d stderr=%q so=%q", code, se, so)
	}
	code, so2, se := run("kanban", "boards", "show")
	if code != 0 || se != "" || strings.Contains(so2, "Task t_diag:") {
		t.Fatalf("boards show %d %q %q", code, se, so2)
	}
}
