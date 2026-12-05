package kanban_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/kanban"
)

func TestShowDiagnosticsStuckInBlocked(t *testing.T) {
	home := p11jHome(t)
	db := seedDiagDB(t, filepath.Join(home, "kanban.db"))
	defer db.Close()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC).Unix()
	blockedAt := now - 48*3600
	if _, err := db.Exec(`INSERT INTO tasks (id, title, assignee, status, priority, workspace_kind, created_at, created_by)
VALUES ('t_show_block','Stuck Show','alice','blocked',1,'local',?, 'tester')`, now-100); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO task_events (task_id, kind, payload, created_at) VALUES ('t_show_block','blocked','{"reason":"need info"}',?)`, blockedAt); err != nil {
		t.Fatal(err)
	}
	s, ok := kanban.GetTaskShow("t_show_block", kanban.ShowTaskOpts{Now: now})
	if !ok {
		t.Fatal("missing")
	}
	if len(s.Diagnostics) == 0 {
		t.Fatal("expected diagnostics")
	}
	out := kanban.FormatTaskShow(*s)
	if !strings.Contains(out, "\n  Diagnostics (") {
		t.Fatalf("missing Diagnostics header: %q", out)
	}
	if !strings.Contains(out, "⚠ [warning] ") || !strings.Contains(out, "blocked for 48h") {
		t.Fatalf("%q", out)
	}
	// show uses with_kind=false — kind prefix must not appear on the head line.
	if strings.Contains(out, "stuck_in_blocked: ") {
		t.Fatalf("show must not print kind: prefix: %q", out)
	}
	// created before diagnostics, started/parents after.
	createdIdx := strings.Index(out, "  created:")
	diagIdx := strings.Index(out, "\n  Diagnostics (")
	if createdIdx < 0 || diagIdx < createdIdx {
		t.Fatalf("diagnostics must follow created: %q", out)
	}
}

func TestShowDiagnosticsUsesTaskGraphContext(t *testing.T) {
	home := p11jHome(t)
	db := seedDiagDB(t, filepath.Join(home, "kanban.db"))
	defer db.Close()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC).Unix()
	started := now - 60
	if _, err := db.Exec(`INSERT INTO tasks (id, title, assignee, status, priority, workspace_kind, created_at, started_at, created_by)
VALUES
 ('t_parent','Parent Open','alice','todo',1,'local',?,NULL,'tester'),
 ('t_child','Child Running','bob','running',1,'local',?,?, 'tester')`, now-100, now-100, started); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO task_links (parent_id, child_id) VALUES ('t_parent','t_child')`); err != nil {
		t.Fatal(err)
	}
	s, ok := kanban.GetTaskShow("t_child", kanban.ShowTaskOpts{Now: now})
	if !ok {
		t.Fatal("missing")
	}
	found := false
	for _, d := range s.Diagnostics {
		if d.Kind == "running_with_open_parents" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected running_with_open_parents from task_graph_context: %#v", s.Diagnostics)
	}
	out := kanban.FormatTaskShow(*s)
	if !strings.Contains(out, "Running while 1 parent(s) are not done") {
		t.Fatalf("%q", out)
	}
	if !strings.Contains(out, "  parents:   t_parent\n") {
		t.Fatalf("parents field still required: %q", out)
	}
}

func TestShowJSONOmitsDiagnostics(t *testing.T) {
	home := p11jHome(t)
	db := seedDiagDB(t, filepath.Join(home, "kanban.db"))
	defer db.Close()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC).Unix()
	blockedAt := now - 48*3600
	if _, err := db.Exec(`INSERT INTO tasks (id, title, assignee, status, priority, workspace_kind, created_at)
VALUES ('t_json_block','JSON','alice','blocked',1,'local',?)`, now-100); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO task_events (task_id, kind, payload, created_at) VALUES ('t_json_block','blocked','{}',?)`, blockedAt); err != nil {
		t.Fatal(err)
	}
	s, ok := kanban.GetTaskShow("t_json_block", kanban.ShowTaskOpts{JSON: true, Now: now})
	if !ok {
		t.Fatal("missing")
	}
	if len(s.Diagnostics) != 0 {
		t.Fatalf("JSON path must not load diagnostics: %#v", s.Diagnostics)
	}
	raw := kanban.FormatTaskShowJSON(*s)
	if strings.Contains(raw, "diagnostics") || strings.Contains(raw, "stuck_in_blocked") {
		t.Fatalf("%s", raw)
	}
}

func TestShowHealthyTaskStillOmitsEmptyDiagnostics(t *testing.T) {
	home := p11jHome(t)
	seedShowDB(t, filepath.Join(home, "kanban.db"))
	s, ok := kanban.GetTaskShow("t_show", kanban.ShowTaskOpts{Now: time.Now().Unix()})
	if !ok {
		t.Fatal("missing")
	}
	out := kanban.FormatTaskShow(*s)
	if strings.Contains(out, "Diagnostics") {
		t.Fatalf("healthy task must not print empty Diagnostics: %q", out)
	}
}

func TestShowDiagnosticsDoesNotCreateDB(t *testing.T) {
	home := p11jHome(t)
	_, ok := kanban.GetTaskShow("missing", kanban.ShowTaskOpts{})
	if ok {
		t.Fatal("expected miss")
	}
	if _, err := os.Stat(filepath.Join(home, "kanban.db")); !os.IsNotExist(err) {
		t.Fatalf("must not create kanban.db: %v", err)
	}
}
