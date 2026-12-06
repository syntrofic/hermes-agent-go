package kanban_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/kanban"
)

func TestCreateBoardWritesMetadataAndSchema(t *testing.T) {
	home := p11jHome(t)
	kanban.SetNowUnixForTest(t, 1700000000)
	meta, err := kanban.CreateBoard("atm10-server", kanban.MetaPatch{})
	if err != nil {
		t.Fatal(err)
	}
	_ = meta
	if meta.Slug != "atm10-server" || meta.Name != "Atm10 Server" {
		t.Fatalf("%#v", meta)
	}
	raw, err := os.ReadFile(filepath.Join(home, "kanban", "boards", "atm10-server", "board.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got["slug"] != "atm10-server" || got["name"] != "Atm10 Server" || got["archived"] != false {
		t.Fatalf("%s", raw)
	}
	if int64(got["created_at"].(float64)) != 1700000000 {
		t.Fatalf("created_at %v", got["created_at"])
	}
	if !strings.Contains(string(raw), `"default_workdir": null`) {
		t.Fatalf("json typography: %s", raw)
	}
	db := filepath.Join(home, "kanban", "boards", "atm10-server", "kanban.db")
	if _, err := os.Stat(db); err != nil {
		t.Fatal(err)
	}
}

func TestCreateBoardAlreadyExistsAndSwitchPointer(t *testing.T) {
	p11jHome(t)
	if _, err := kanban.CreateBoard("alpha", kanban.MetaPatch{}); err != nil {
		t.Fatal(err)
	}
	name := "Alpha One"
	meta, err := kanban.CreateBoard("alpha", kanban.MetaPatch{Name: &name})
	if err != nil {
		t.Fatal(err)
	}
	if meta.Name != "Alpha One" {
		t.Fatalf("%#v", meta)
	}
	if _, err := kanban.SetCurrentBoard("alpha"); err != nil {
		t.Fatal(err)
	}
	if kanban.CurrentBoard() != "alpha" {
		t.Fatalf("current %q", kanban.CurrentBoard())
	}
	cur, err := os.ReadFile(kanban.CurrentBoardPath())
	if err != nil {
		t.Fatal(err)
	}
	if string(cur) != "alpha\n" {
		t.Fatalf("current file %q", cur)
	}
}

func TestRemoveBoardArchivesTombstoneAndClearsCurrent(t *testing.T) {
	home := p11jHome(t)
	kanban.SetNowUnixForTest(t, 1700000001)
	name := "Keep Me"
	if _, err := kanban.CreateBoard("keepname", kanban.MetaPatch{Name: &name}); err != nil {
		t.Fatal(err)
	}
	if _, err := kanban.SetCurrentBoard("keepname"); err != nil {
		t.Fatal(err)
	}
	res, err := kanban.RemoveBoard("keepname", true)
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "archived" || !strings.Contains(res.NewPath, "keepname-1700000001") {
		t.Fatalf("%#v", res)
	}
	if kanban.CurrentBoard() != "default" {
		t.Fatalf("current %q", kanban.CurrentBoard())
	}
	meta := kanban.ReadMetadata("keepname")
	if !meta.Archived || meta.Name != "Keep Me" {
		t.Fatalf("%#v", meta)
	}
	if _, err := os.Stat(filepath.Join(home, "kanban", "boards", "_archived", "keepname-1700000001", "board.json")); err != nil {
		t.Fatal(err)
	}
	if kanban.BoardExists("keepname") && !kanban.ReadMetadata("keepname").Archived {
		t.Fatal("live board should not exist")
	}
	// archive is still "exists" because tombstone board.json is present
	if !kanban.BoardExists("keepname") {
		t.Fatal("tombstone should still count as exists (board.json present)")
	}
}

func TestRemoveBoardRejectsDefaultAndHardDelete(t *testing.T) {
	p11jHome(t)
	if _, err := kanban.RemoveBoard("default", true); err == nil || !strings.Contains(err.Error(), "cannot be removed") {
		t.Fatalf("%v", err)
	}
	if _, err := kanban.CreateBoard("nuked", kanban.MetaPatch{}); err != nil {
		t.Fatal(err)
	}
	res, err := kanban.RemoveBoard("nuked", false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "deleted" {
		t.Fatalf("%#v", res)
	}
	if kanban.BoardExists("nuked") {
		t.Fatal("hard delete left a board")
	}
}

func TestCreateClearsArchiveTombstone(t *testing.T) {
	p11jHome(t)
	if _, err := kanban.CreateBoard("recycle", kanban.MetaPatch{}); err != nil {
		t.Fatal(err)
	}
	if _, err := kanban.RemoveBoard("recycle", true); err != nil {
		t.Fatal(err)
	}
	meta, err := kanban.CreateBoard("recycle", kanban.MetaPatch{})
	if err != nil {
		t.Fatal(err)
	}
	if meta.Archived {
		t.Fatalf("expected live board, got %#v", meta)
	}
	if _, err := os.Stat(kanban.DBPath("recycle")); err != nil {
		t.Fatal(err)
	}
}
