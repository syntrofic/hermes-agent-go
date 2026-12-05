package kanban_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/kanban"
)

func TestMaxRetriesShowLineTypography(t *testing.T) {
	five := 5
	three := 3
	two := 2
	if got := kanban.MaxRetriesShowLine(&five, &three); got != "  max-retries: 5 (task)\n" {
		t.Fatalf("%q", got)
	}
	if got := kanban.MaxRetriesShowLine(nil, &three); got != "  max-retries: 3 (config kanban.failure_limit)\n" {
		t.Fatalf("%q", got)
	}
	if got := kanban.MaxRetriesShowLine(nil, &two); got != "  max-retries: 2 (default)\n" {
		t.Fatalf("config==default must still say default: %q", got)
	}
	if got := kanban.MaxRetriesShowLine(nil, nil); got != "  max-retries: 2 (default)\n" {
		t.Fatalf("%q", got)
	}
}

func TestLoadKanbanFailureLimitFromFixture(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	t.Setenv("HERMES_KANBAN_HOME", "")
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(
		"model: mock-model\nkanban:\n  failure_limit: 7\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := kanban.LoadKanbanFailureLimit()
	if got == nil || *got != 7 {
		t.Fatalf("%v", got)
	}
}

func TestFormatTaskShowUsesConfigFailureLimit(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	t.Setenv("HERMES_KANBAN_HOME", home)
	t.Setenv("HERMES_KANBAN_BOARD", "")
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(
		"kanban:\n  failure_limit: 4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	seedTasksDB(t, filepath.Join(home, "kanban.db"), `
INSERT INTO tasks (id, title, assignee, status, priority, workspace_kind, created_at, created_by)
VALUES ('t_cfg', 'Cfg limit', NULL, 'todo', 0, 'local', 1700000000, 'tester');
`)
	s, ok := kanban.GetTaskShow("t_cfg", kanban.ShowTaskOpts{})
	if !ok {
		t.Fatal("missing")
	}
	out := kanban.FormatTaskShow(*s)
	if !strings.Contains(out, "  max-retries: 4 (config kanban.failure_limit)\n") {
		t.Fatalf("%q", out)
	}
	if strings.Contains(out, "(default)") {
		t.Fatalf("must not also print default: %q", out)
	}
}

func TestFormatTaskShowDefaultWhenConfigEqualsDefault(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	t.Setenv("HERMES_KANBAN_HOME", home)
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(
		"kanban:\n  failure_limit: 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	seedTasksDB(t, filepath.Join(home, "kanban.db"), `
INSERT INTO tasks (id, title, assignee, status, priority, workspace_kind, created_at, created_by)
VALUES ('t_def', 'Defaultish', NULL, 'todo', 0, 'local', 1700000000, 'tester');
`)
	s, ok := kanban.GetTaskShow("t_def", kanban.ShowTaskOpts{})
	if !ok {
		t.Fatal("missing")
	}
	out := kanban.FormatTaskShow(*s)
	if !strings.Contains(out, "  max-retries: 2 (default)\n") {
		t.Fatalf("%q", out)
	}
	if strings.Contains(out, "config kanban.failure_limit") {
		t.Fatalf("%q", out)
	}
}

func TestFormatTaskShowTaskMaxRetriesBeatsConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	t.Setenv("HERMES_KANBAN_HOME", home)
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(
		"kanban:\n  failure_limit: 9\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	seedTasksDB(t, filepath.Join(home, "kanban.db"), `
INSERT INTO tasks (id, title, assignee, status, priority, workspace_kind, created_at, max_retries, created_by)
VALUES ('t_task', 'Task wins', NULL, 'todo', 0, 'local', 1700000000, 3, 'tester');
`)
	s, ok := kanban.GetTaskShow("t_task", kanban.ShowTaskOpts{})
	if !ok {
		t.Fatal("missing")
	}
	out := kanban.FormatTaskShow(*s)
	if !strings.Contains(out, "  max-retries: 3 (task)\n") {
		t.Fatalf("%q", out)
	}
	if strings.Contains(out, "failure_limit") {
		t.Fatalf("%q", out)
	}
}

func TestFormatTaskShowDoesNotCreateDB(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	t.Setenv("HERMES_KANBAN_HOME", home)
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("kanban:\n  failure_limit: 5\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, ok := kanban.GetTaskShow("missing", kanban.ShowTaskOpts{})
	if ok {
		t.Fatal("expected miss")
	}
	if _, err := os.Stat(filepath.Join(home, "kanban.db")); !os.IsNotExist(err) {
		t.Fatalf("must not create kanban.db: %v", err)
	}
}
