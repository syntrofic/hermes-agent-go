package cli

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestKanbanShowDiagnosticsSectionCLI(t *testing.T) {
	home := p11mHome(t)
	dbPath := filepath.Join(home, "kanban.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC).Unix()
	blockedAt := now - 48*3600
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
CREATE TABLE task_comments (id INTEGER PRIMARY KEY, task_id TEXT, author TEXT, body TEXT, created_at INTEGER);
CREATE TABLE task_events (id INTEGER PRIMARY KEY, task_id TEXT, kind TEXT, payload TEXT, created_at INTEGER, run_id INTEGER);
CREATE TABLE task_runs (
  id INTEGER PRIMARY KEY, task_id TEXT, profile TEXT, step_key TEXT, status TEXT, outcome TEXT,
  summary TEXT, error TEXT, metadata TEXT, worker_pid INTEGER, started_at INTEGER, ended_at INTEGER
);
INSERT INTO tasks (id, title, assignee, status, priority, workspace_kind, created_at, created_by)
VALUES ('t_cli_diag','CLI Diag','alice','blocked',1,'local',?, 'user');
INSERT INTO task_events (task_id, kind, payload, created_at) VALUES ('t_cli_diag','blocked','{"reason":"x"}',?);
`, now-100, blockedAt)
	if err != nil {
		t.Fatal(err)
	}
	// Freeze "now" via a long blocked age relative to wall clock: 48h ago from real now
	// so stuck_in_blocked fires without ShowTaskOpts.Now in CLI.
	// Re-write event to wall-clock based time.
	wall := time.Now().Unix()
	if _, err := db.Exec(`UPDATE task_events SET created_at = ? WHERE task_id = 't_cli_diag'`, wall-48*3600); err != nil {
		t.Fatal(err)
	}
	code, so, se := run("kanban", "show", "t_cli_diag")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	if !strings.Contains(so, "Diagnostics (") || !strings.Contains(so, "[warning]") {
		t.Fatalf("%q", so)
	}
	if _, err := os.Stat(filepath.Join(home, "kanban", "current")); !os.IsNotExist(err) {
		t.Fatalf("must not create current: %v", err)
	}
}
