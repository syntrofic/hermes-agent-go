package cli

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/kanban"
	_ "modernc.org/sqlite"
)

func p11oHome(t *testing.T) string {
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

func TestKanbanDiagnosticsTriageAuxRuntime(t *testing.T) {
	home := p11oHome(t)
	// oneshotHome seeds model: mock-model which would suppress triage_aux; clear it.
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("model: \"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(home, "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now().Unix()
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
INSERT INTO tasks (id, title, status, priority, workspace_kind, created_at)
VALUES ('t_triage_cli','Triage','triage',1,'local',?);`, now)
	if err != nil {
		t.Fatal(err)
	}
	code, so, se := run("kanban", "diagnostics", "--task", "t_triage_cli")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	if !strings.Contains(so, "triage_aux_unavailable:") {
		t.Fatalf("%q", so)
	}
}

func TestKanbanDiagnosticsStaleRunningCLI(t *testing.T) {
	home := p11oHome(t)
	db, err := sql.Open("sqlite", filepath.Join(home, "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now().Unix()
	expires := now - 3*3600
	lock := kanban.HostPrefix() + "testonly"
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
INSERT INTO tasks (id, title, assignee, status, priority, workspace_kind, created_at, claim_lock, claim_expires, worker_pid, last_heartbeat_at)
VALUES ('t_stale_cli','Stale','dev','running',1,'local',?,?,?,?,?);`, now, lock, expires, 999999996, now-7200)
	if err != nil {
		t.Fatal(err)
	}
	code, so, se := run("kanban", "diagnostics", "--task", "t_stale_cli")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	if !strings.Contains(so, "stale_running:") {
		t.Fatalf("%q", so)
	}
}
