package kanban_test

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/kanban"
	_ "modernc.org/sqlite"
)

func p11jHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	t.Setenv("HERMES_KANBAN_HOME", "")
	os.Unsetenv("HERMES_KANBAN_HOME")
	t.Setenv("HERMES_KANBAN_BOARD", "")
	os.Unsetenv("HERMES_KANBAN_BOARD")
	t.Setenv("HERMES_KANBAN_DB", "")
	os.Unsetenv("HERMES_KANBAN_DB")
	return home
}

func writeBoard(t *testing.T, home, slug, name string, archived bool) {
	t.Helper()
	dir := filepath.Join(home, "kanban", "boards", slug)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	meta := map[string]any{"name": name, "archived": archived, "description": "TESTONLY board"}
	b, _ := json.Marshal(meta)
	if err := os.WriteFile(filepath.Join(dir, "board.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestListBoardsAlwaysIncludesDefault(t *testing.T) {
	p11jHome(t)
	boards := kanban.ListBoards(kanban.ListOpts{})
	if len(boards) != 1 || boards[0].Slug != "default" || !boards[0].IsCurrent {
		t.Fatalf("%#v", boards)
	}
	if boards[0].Total != 0 || boards[0].Name != "Default" {
		t.Fatalf("%#v", boards[0])
	}
	out := kanban.FormatList(boards, kanban.ListOpts{})
	if !strings.Contains(out, "default") || !strings.Contains(out, "(empty)") {
		t.Fatalf("%q", out)
	}
	if !strings.Contains(out, "Current board: default") {
		t.Fatalf("%q", out)
	}
	if strings.Contains(out, "Switch boards") {
		t.Fatalf("single board should omit switch tip: %q", out)
	}
}

func TestListBoardsJSONAndNamed(t *testing.T) {
	home := p11jHome(t)
	writeBoard(t, home, "testonly-alpha", "Alpha Board", false)
	boards := kanban.ListBoards(kanban.ListOpts{JSON: true})
	if len(boards) != 2 {
		t.Fatalf("%d %#v", len(boards), boards)
	}
	out := kanban.FormatList(boards, kanban.ListOpts{JSON: true})
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("%v", rows)
	}
	text := kanban.FormatList(boards, kanban.ListOpts{})
	if !strings.Contains(text, "testonly-alpha") || !strings.Contains(text, "Alpha Board") {
		t.Fatalf("%q", text)
	}
	if !strings.Contains(text, "Switch boards with `hermes kanban boards switch <slug>`.") {
		t.Fatalf("%q", text)
	}
}

func TestListBoardsHidesArchivedUnlessAll(t *testing.T) {
	home := p11jHome(t)
	writeBoard(t, home, "testonly-old", "Old", true)
	boards := kanban.ListBoards(kanban.ListOpts{})
	for _, b := range boards {
		if b.Slug == "testonly-old" {
			t.Fatalf("archived visible without --all")
		}
	}
	boards = kanban.ListBoards(kanban.ListOpts{All: true})
	found := false
	for _, b := range boards {
		if b.Slug == "testonly-old" {
			found = true
			if !b.Archived {
				t.Fatalf("%#v", b)
			}
		}
	}
	if !found {
		t.Fatal("missing archived with --all")
	}
	out := kanban.FormatList(boards, kanban.ListOpts{All: true})
	if !strings.Contains(out, "[archived]") {
		t.Fatalf("%q", out)
	}
}

func TestListBoardsTaskCounts(t *testing.T) {
	home := p11jHome(t)
	writeBoard(t, home, "testonly-cnt", "Counted", false)
	dbPath := filepath.Join(home, "kanban", "boards", "testonly-cnt", "kanban.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE tasks (id TEXT, status TEXT); INSERT INTO tasks VALUES ('t1','todo'),('t2','todo'),('t3','done');`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	boards := kanban.ListBoards(kanban.ListOpts{})
	var got *kanban.Board
	for i := range boards {
		if boards[i].Slug == "testonly-cnt" {
			got = &boards[i]
		}
	}
	if got == nil || got.Counts["todo"] != 2 || got.Counts["done"] != 1 || got.Total != 3 {
		t.Fatalf("%#v", got)
	}
	out := kanban.FormatList(boards, kanban.ListOpts{})
	if !strings.Contains(out, "done=1, todo=2") {
		t.Fatalf("%q", out)
	}
}

func TestListBoardsSymlinkEscapeRefused(t *testing.T) {
	home := p11jHome(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "board.json"), []byte(`{"name":"evil"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(home, "kanban", "boards")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "testonly-escape")); err != nil {
		t.Fatal(err)
	}
	boards := kanban.ListBoards(kanban.ListOpts{})
	for _, b := range boards {
		if b.Slug == "testonly-escape" || b.Name == "evil" {
			t.Fatalf("escape listed: %#v", b)
		}
	}
}

func TestCurrentBoardFromFile(t *testing.T) {
	home := p11jHome(t)
	writeBoard(t, home, "testonly-cur", "Current", false)
	dir := filepath.Join(home, "kanban")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "current"), []byte("testonly-cur\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := kanban.CurrentBoard(); got != "testonly-cur" {
		t.Fatalf("%q", got)
	}
	boards := kanban.ListBoards(kanban.ListOpts{})
	for _, b := range boards {
		if b.Slug == "testonly-cur" && !b.IsCurrent {
			t.Fatalf("%#v", b)
		}
		if b.Slug == "default" && b.IsCurrent {
			t.Fatalf("default still current")
		}
	}
}
