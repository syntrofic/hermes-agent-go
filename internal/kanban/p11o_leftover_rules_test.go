package kanban_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/kanban"
)

func TestTriageAuxUnavailableFiresWithoutModel(t *testing.T) {
	cfg := kanban.DiagConfig{
		"kanban":    map[string]any{"auto_decompose": true},
		"auxiliary": map[string]any{"kanban_decomposer": map[string]any{"provider": "auto"}, "triage_specifier": map[string]any{"provider": "auto"}},
		"model":     "",
	}
	task := kanban.DiagTask{Task: kanban.Task{ID: "t_triage", Title: "T", Status: "triage"}}
	dl := kanban.ComputeTaskDiagnostics(task, nil, nil, 100, cfg, nil)
	found := false
	for _, d := range dl {
		if d.Kind == "triage_aux_unavailable" {
			found = true
			if d.Severity != "warning" || !strings.Contains(d.Title, "decomposer") {
				t.Fatalf("%#v", d)
			}
		}
	}
	if !found {
		t.Fatalf("%#v", dl)
	}
}

func TestTriageAuxSilentWithoutConfigContext(t *testing.T) {
	task := kanban.DiagTask{Task: kanban.Task{ID: "t_triage", Status: "triage"}}
	dl := kanban.ComputeTaskDiagnostics(task, nil, nil, 100, kanban.DiagConfig{}, nil)
	for _, d := range dl {
		if d.Kind == "triage_aux_unavailable" {
			t.Fatalf("should stay silent: %#v", d)
		}
	}
}

func TestTriageAuxSuppressedWhenMainModelVisible(t *testing.T) {
	cfg := kanban.DiagConfig{
		"kanban":    map[string]any{"auto_decompose": true},
		"auxiliary": map[string]any{},
		"model":     map[string]any{"provider": "openai", "default": "gpt-test"},
	}
	task := kanban.DiagTask{Task: kanban.Task{ID: "t_triage", Status: "triage"}}
	dl := kanban.ComputeTaskDiagnostics(task, nil, nil, 100, cfg, nil)
	for _, d := range dl {
		if d.Kind == "triage_aux_unavailable" {
			t.Fatalf("suppressed: %#v", d)
		}
	}
}

func TestStaleRunningDeadPID(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC).Unix()
	expires := now - 2*3600
	lock := kanban.HostPrefix() + "999001"
	deadPID := int64(999999999) // not a real process
	task := kanban.DiagTask{
		Task:         kanban.Task{ID: "t_stale", Title: "Stuck run", Status: "running"},
		ClaimLock:    &lock,
		ClaimExpires: &expires,
		WorkerPID:    &deadPID,
	}
	dl := kanban.ComputeTaskDiagnostics(task, nil, nil, now, nil, nil)
	found := false
	for _, d := range dl {
		if d.Kind == "stale_running" {
			found = true
			if d.Severity != "error" { // 2h >= 2x 1h grace
				t.Fatalf("sev %s", d.Severity)
			}
			if !strings.Contains(d.Title, "past its expired claim") {
				t.Fatalf("%q", d.Title)
			}
		}
	}
	if !found {
		t.Fatalf("%#v", dl)
	}
}

func TestStaleRunningForeignHostSkipped(t *testing.T) {
	now := int64(1_000_000)
	expires := now - 10_000
	lock := "other-host:1"
	pid := int64(999999998)
	task := kanban.DiagTask{
		Task:         kanban.Task{ID: "t_foreign", Status: "running"},
		ClaimLock:    &lock,
		ClaimExpires: &expires,
		WorkerPID:    &pid,
	}
	dl := kanban.ComputeTaskDiagnostics(task, nil, nil, now, nil, nil)
	for _, d := range dl {
		if d.Kind == "stale_running" {
			t.Fatalf("foreign host must skip: %#v", d)
		}
	}
}

func TestStaleRunningRecentHeartbeatSkipped(t *testing.T) {
	now := int64(1_000_000)
	expires := now - 10_000
	hb := now - 60
	lock := kanban.HostPrefix() + "1"
	pid := int64(999999997)
	task := kanban.DiagTask{
		Task:            kanban.Task{ID: "t_hb", Status: "running"},
		ClaimLock:       &lock,
		ClaimExpires:    &expires,
		LastHeartbeatAt: &hb,
		WorkerPID:       &pid,
	}
	dl := kanban.ComputeTaskDiagnostics(task, nil, nil, now, nil, nil)
	for _, d := range dl {
		if d.Kind == "stale_running" {
			t.Fatalf("fresh heartbeat must skip: %#v", d)
		}
	}
}

func TestListDiagnosticsTriageFromRuntimeConfig(t *testing.T) {
	home := p11jHome(t)
	// Empty model in defaults → triage fires when status=triage.
	db := seedDiagDB(t, filepath.Join(home, "kanban.db"))
	defer db.Close()
	now := time.Now().Unix()
	if _, err := db.Exec(`INSERT INTO tasks (id, title, assignee, status, priority, workspace_kind, created_at)
VALUES ('t_tr','Needs model',NULL,'triage',1,'local',?)`, now); err != nil {
		t.Fatal(err)
	}
	// Ensure worker_started_at column exists for other scans (seedDiagDB may need alter).
	diags, _, err := kanban.ListDiagnostics(kanban.DiagOpts{Now: now, TaskID: "t_tr"})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, d := range diags["t_tr"] {
		if d.Kind == "triage_aux_unavailable" {
			found = true
		}
	}
	if !found {
		// Runtime config from Load() should include auxiliary/model defaults.
		t.Fatalf("expected triage_aux from runtime config: %#v allow=%q home=%s", diags["t_tr"], kanban.DispatchProfilesAllowlistSummary(), os.Getenv("HERMES_HOME"))
	}
}
