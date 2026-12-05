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

func TestShowBoardDefaultTypography(t *testing.T) {
	home := p11jHome(t)
	b := kanban.ShowBoard("")
	if b.Slug != "default" || b.Name != "Default" {
		t.Fatalf("%#v", b)
	}
	out := kanban.FormatShow(b)
	wantDB := filepath.Join(home, "kanban.db")
	for _, want := range []string{
		"Current board: default\n",
		"  Display name: Default\n",
		"  DB path:      " + wantDB + "\n",
		"  Tasks:        0 total\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
	if strings.Contains(out, "Description:") {
		t.Fatalf("empty description should omit line: %q", out)
	}
}

func TestShowBoardNamedCurrentWithCounts(t *testing.T) {
	home := p11jHome(t)
	writeBoard(t, home, "testonly-show", "Show Board", false)
	// enrich description
	metaPath := filepath.Join(home, "kanban", "boards", "testonly-show", "board.json")
	if err := os.WriteFile(metaPath, []byte(`{"name":"Show Board","description":"TESTONLY desc"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "kanban"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "kanban", "current"), []byte("testonly-show\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(home, "kanban", "boards", "testonly-show", "kanban.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE tasks (id TEXT, status TEXT); INSERT INTO tasks VALUES ('a','todo'),('b','done');`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	b := kanban.ShowBoard("")
	if b.Slug != "testonly-show" || b.Total != 2 {
		t.Fatalf("%#v", b)
	}
	out := kanban.FormatShow(b)
	for _, want := range []string{
		"Current board: testonly-show\n",
		"  Display name: Show Board\n",
		"  Description:  TESTONLY desc\n",
		"  DB path:      " + dbPath + "\n",
		"  Tasks:        2 total (done=1, todo=1)\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
}

func TestShowBoardEnvPin(t *testing.T) {
	home := p11jHome(t)
	writeBoard(t, home, "testonly-env", "Env Board", false)
	t.Setenv("HERMES_KANBAN_BOARD", "testonly-env")
	b := kanban.ShowBoard("")
	if b.Slug != "testonly-env" {
		t.Fatalf("%#v", b)
	}
	out := kanban.FormatShow(b)
	if !strings.HasPrefix(out, "Current board: testonly-env\n") {
		t.Fatalf("%q", out)
	}
}

func TestShowBoardExplicitSlug(t *testing.T) {
	home := p11jHome(t)
	writeBoard(t, home, "testonly-explicit", "Explicit", false)
	// current stays default; ShowBoard("testonly-explicit") still reads that board
	b := kanban.ShowBoard("testonly-explicit")
	if b.Slug != "testonly-explicit" || b.IsCurrent {
		t.Fatalf("%#v", b)
	}
	_ = home
}

func TestShowBoardDoesNotCreateFiles(t *testing.T) {
	home := p11jHome(t)
	_ = kanban.ShowBoard("")
	_ = kanban.FormatShow(kanban.ShowBoard(""))
	if _, err := os.Stat(filepath.Join(home, "kanban.db")); !os.IsNotExist(err) {
		t.Fatalf("must not create kanban.db: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "kanban", "current")); !os.IsNotExist(err) {
		t.Fatalf("must not create current pointer: %v", err)
	}
	// board.json for default also must not appear
	if _, err := os.Stat(filepath.Join(home, "kanban", "boards", "default", "board.json")); !os.IsNotExist(err) {
		t.Fatalf("must not create default board.json: %v", err)
	}
}

func TestShowBoardJSONRoundTripFields(t *testing.T) {
	// ensure Board still marshals for list; show is text-only officially
	home := p11jHome(t)
	writeBoard(t, home, "testonly-js", "JS", false)
	b := kanban.ShowBoard("testonly-js")
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"slug":"testonly-js"`) {
		t.Fatalf("%s", raw)
	}
}
