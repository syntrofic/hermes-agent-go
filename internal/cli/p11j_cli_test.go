package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func p11jHome(t *testing.T) string {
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

func TestKanbanBoardsListEmptyDefault(t *testing.T) {
	p11jHome(t)
	code, so, se := run("kanban", "boards", "list")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	if !strings.Contains(so, "default") || !strings.Contains(so, "Current board: default") {
		t.Fatalf("%q", so)
	}
	code, so2, se := run("kanban", "boards")
	if code != 0 || se != "" || so2 != so {
		t.Fatalf("bare boards exit %d stderr=%q so2=%q so=%q", code, se, so2, so)
	}
}

func TestKanbanBoardsListJSON(t *testing.T) {
	home := p11jHome(t)
	dir := filepath.Join(home, "kanban", "boards", "testonly-cli")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "board.json"), []byte(`{"name":"CLI Board"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	code, so, se := run("kanban", "boards", "list", "--json")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(so), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) < 2 {
		t.Fatalf("%v", rows)
	}
}

func TestKanbanMutatingVerbsStayUnimplemented(t *testing.T) {
	p11jHome(t)
	for _, args := range [][]string{
		{"kanban"},
		{"kanban", "boards", "create", "testonly-x"},
		{"kanban", "boards", "switch", "testonly-x"},
		{"kanban", "boards", "rm", "testonly-x"},
		{"kanban", "list"},
		{"kanban", "init"},
	} {
		code, so, se := run(args...)
		if code != 70 || so != "" || !strings.Contains(se, "not implemented yet in hermes-agent-go") {
			t.Fatalf("%v exit %d stdout=%q stderr=%q", args, code, so, se)
		}
	}
}
