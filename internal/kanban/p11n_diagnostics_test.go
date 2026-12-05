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

func seedDiagDB(t *testing.T, dbPath string) *sql.DB {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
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
);`)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func TestDiagnosticsEmptyBoardNoCreate(t *testing.T) {
	home := p11jHome(t)
	diags, meta, err := kanban.ListDiagnostics(kanban.DiagOpts{})
	if err != nil || len(diags) != 0 || len(meta) != 0 {
		t.Fatalf("%v %#v %#v", err, diags, meta)
	}
	out := kanban.FormatDiagnosticsText(diags, meta, "any")
	if out != "kanban.dispatch_profiles: any\nNo active diagnostics on this board.\n" {
		t.Fatalf("%q", out)
	}
	if _, err := os.Stat(filepath.Join(home, "kanban.db")); !os.IsNotExist(err) {
		t.Fatalf("created db: %v", err)
	}
}

func TestDiagnosticsStuckInBlocked(t *testing.T) {
	home := p11jHome(t)
	db := seedDiagDB(t, filepath.Join(home, "kanban.db"))
	defer db.Close()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC).Unix()
	blockedAt := now - 48*3600
	if _, err := db.Exec(`INSERT INTO tasks (id, title, assignee, status, priority, workspace_kind, created_at)
VALUES ('t_block','Stuck','alice','blocked',1,'local',?)`, now-100); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO task_events (task_id, kind, payload, created_at) VALUES ('t_block','blocked','{"reason":"need info"}',?)`, blockedAt); err != nil {
		t.Fatal(err)
	}
	diags, meta, err := kanban.ListDiagnostics(kanban.DiagOpts{Now: now})
	if err != nil {
		t.Fatal(err)
	}
	dl := diags["t_block"]
	if len(dl) == 0 {
		t.Fatalf("expected stuck_in_blocked; meta=%#v", meta)
	}
	found := false
	for _, d := range dl {
		if d.Kind == "stuck_in_blocked" && d.Severity == "warning" {
			found = true
			if !strings.Contains(d.Title, "blocked for 48h") {
				t.Fatalf("title %q", d.Title)
			}
		}
	}
	if !found {
		t.Fatalf("%#v", dl)
	}
	out := kanban.FormatDiagnosticsText(diags, meta, "any")
	if !strings.Contains(out, "stuck_in_blocked:") || !strings.Contains(out, "⚠ [warning]") {
		t.Fatalf("%s", out)
	}
}

func TestDiagnosticsStrandedInReady(t *testing.T) {
	home := p11jHome(t)
	db := seedDiagDB(t, filepath.Join(home, "kanban.db"))
	defer db.Close()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC).Unix()
	readySince := now - 2*3600
	if _, err := db.Exec(`INSERT INTO tasks (id, title, assignee, status, priority, workspace_kind, created_at)
VALUES ('t_ready','Waiting','worker-a','ready',1,'local',?)`, readySince); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO task_events (task_id, kind, payload, created_at) VALUES ('t_ready','promoted','{}',?)`, readySince); err != nil {
		t.Fatal(err)
	}
	diags, _, err := kanban.ListDiagnostics(kanban.DiagOpts{Now: now})
	if err != nil {
		t.Fatal(err)
	}
	dl := diags["t_ready"]
	found := false
	for _, d := range dl {
		if d.Kind == "stranded_in_ready" {
			found = true
			if d.Severity != "error" { // 2h >= 2x 30m threshold
				t.Fatalf("sev %s", d.Severity)
			}
		}
	}
	if !found {
		t.Fatalf("%#v", dl)
	}
}

func TestDiagnosticsTaskNotFound(t *testing.T) {
	p11jHome(t)
	_, _, err := kanban.ListDiagnostics(kanban.DiagOpts{TaskID: "TESTONLY-missing"})
	if err == nil || !strings.HasPrefix(err.Error(), "no such task:") {
		t.Fatalf("%v", err)
	}
}

func TestDiagnosticsJSONAllowlistTrailer(t *testing.T) {
	home := p11jHome(t)
	db := seedDiagDB(t, filepath.Join(home, "kanban.db"))
	defer db.Close()
	now := time.Now().Unix()
	_, err := db.Exec(`INSERT INTO tasks (id, title, assignee, status, priority, workspace_kind, created_at)
VALUES ('t_ok','Fine','alice','todo',1,'local',?)`, now)
	if err != nil {
		t.Fatal(err)
	}
	diags, meta, err := kanban.ListDiagnostics(kanban.DiagOpts{Now: now})
	if err != nil {
		t.Fatal(err)
	}
	raw := kanban.FormatDiagnosticsJSON(diags, meta, "any")
	var rows []map[string]any
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 {
		t.Fatal("empty")
	}
	last := rows[len(rows)-1]
	if last["task_id"] != nil {
		t.Fatalf("%v", last)
	}
	if last["dispatch_profiles"] != "any" {
		t.Fatalf("%v", last)
	}
}

func TestDiagnosticsAllowlistFromFixtureConfig(t *testing.T) {
	home := p11jHome(t)
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("kanban:\n  dispatch_profiles:\n    - TESTONLY-sage\n    - worker-b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := kanban.DispatchProfilesAllowlistSummary()
	if s != "testonly-sage, worker-b" {
		t.Fatalf("%q", s)
	}
}

func TestDiagnosticsSeverityFloor(t *testing.T) {
	home := p11jHome(t)
	db := seedDiagDB(t, filepath.Join(home, "kanban.db"))
	defer db.Close()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC).Unix()
	if _, err := db.Exec(`INSERT INTO tasks (id, title, assignee, status, priority, workspace_kind, created_at)
VALUES ('t_block','Stuck','alice','blocked',1,'local',?)`, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO task_events (task_id, kind, payload, created_at) VALUES ('t_block','blocked','{}',?)`, now-48*3600); err != nil {
		t.Fatal(err)
	}
	diags, _, err := kanban.ListDiagnostics(kanban.DiagOpts{Now: now, Severity: "error"})
	if err != nil {
		t.Fatal(err)
	}
	if len(diags) != 0 {
		t.Fatalf("warning should be filtered: %#v", diags)
	}
}

func TestComputeStuckRuleDirect(t *testing.T) {
	now := int64(1_000_000)
	task := kanban.DiagTask{Task: kanban.Task{ID: "t1", Title: "T", Status: "blocked"}}
	ts := now - 50*3600
	ev := []kanban.ShowEvent{{Kind: "blocked", CreatedAt: &ts, Payload: map[string]any{"reason": "x"}}}
	dl := kanban.ComputeTaskDiagnostics(task, ev, nil, now, nil, nil)
	if len(dl) != 1 || dl[0].Kind != "stuck_in_blocked" {
		t.Fatalf("%#v", dl)
	}
}
