package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func p11kHome(t *testing.T) string {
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

func TestKanbanBoardsShowDefault(t *testing.T) {
	home := p11kHome(t)
	code, so, se := run("kanban", "boards", "show")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	wantDB := filepath.Join(home, "kanban.db")
	want := "Current board: default\n" +
		"  Display name: Default\n" +
		"  DB path:      " + wantDB + "\n" +
		"  Tasks:        0 total\n"
	if so != want {
		t.Fatalf("got %q want %q", so, want)
	}
	// alias current
	code, so2, se := run("kanban", "boards", "current")
	if code != 0 || se != "" || so2 != so {
		t.Fatalf("alias exit %d stderr=%q so2=%q", code, se, so2)
	}
}

func TestKanbanBoardsShowNamedCurrent(t *testing.T) {
	home := p11kHome(t)
	dir := filepath.Join(home, "kanban", "boards", "testonly-show-cli")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "board.json"), []byte(`{"name":"CLI Show","description":"hello"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "kanban"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "kanban", "current"), []byte("testonly-show-cli\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, so, se := run("kanban", "boards", "show")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	if !strings.Contains(so, "Current board: testonly-show-cli\n") {
		t.Fatalf("%q", so)
	}
	if !strings.Contains(so, "  Display name: CLI Show\n") {
		t.Fatalf("%q", so)
	}
	if !strings.Contains(so, "  Description:  hello\n") {
		t.Fatalf("%q", so)
	}
	if !strings.Contains(so, "  Tasks:        0 total\n") {
		t.Fatalf("%q", so)
	}
	// list still works
	code, soList, se := run("kanban", "boards", "list")
	if code != 0 || se != "" || !strings.Contains(soList, "testonly-show-cli") {
		t.Fatalf("list drifted exit %d stderr=%q out=%q", code, se, soList)
	}
}

func TestKanbanBoardsShowDoesNotCreate(t *testing.T) {
	home := p11kHome(t)
	code, _, se := run("kanban", "boards", "show")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q", code, se)
	}
	if _, err := os.Stat(filepath.Join(home, "kanban.db")); !os.IsNotExist(err) {
		t.Fatalf("created db: %v", err)
	}
}
