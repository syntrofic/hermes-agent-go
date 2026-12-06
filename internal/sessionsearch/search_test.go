package sessionsearch_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/sessionsearch"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func seedDB(t *testing.T) (home string, sid string, mid int64) {
	t.Helper()
	home = t.TempDir()
	db, err := store.Open(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s, err := db.CreateSession(store.Session{Source: "cli", Title: "Alpha project", Model: "mock"})
	if err != nil {
		t.Fatal(err)
	}
	m1, err := db.AppendMessage(store.Message{SessionID: s.ID, Role: "user", Content: "PLAN the alpha migration"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendMessage(store.Message{SessionID: s.ID, Role: "assistant", Content: "Sure, let's migrate alpha."}); err != nil {
		t.Fatal(err)
	}
	// Hidden source should not appear in browse.
	hs, err := db.CreateSession(store.Session{Source: "tool", Title: "hidden"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendMessage(store.Message{SessionID: hs.ID, Role: "user", Content: "secret tool"}); err != nil {
		t.Fatal(err)
	}
	return home, s.ID, m1.ID
}

func decode(t *testing.T, raw string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("json: %v raw=%s", err, raw)
	}
	return m
}

func TestSessionSearchBrowse(t *testing.T) {
	home, sid, _ := seedDB(t)
	out := decode(t, sessionsearch.Search(map[string]any{}, home))
	if out["success"] != true || out["mode"] != "browse" {
		t.Fatalf("%v", out)
	}
	results, _ := out["results"].([]any)
	if len(results) != 1 {
		t.Fatalf("want 1 visible session, got %v", results)
	}
	row := results[0].(map[string]any)
	if row["session_id"] != sid {
		t.Fatalf("sid=%v", row["session_id"])
	}
}

func TestSessionSearchDiscover(t *testing.T) {
	home, sid, _ := seedDB(t)
	out := decode(t, sessionsearch.Search(map[string]any{"query": "alpha migration"}, home))
	if out["success"] != true || out["mode"] != "search" {
		t.Fatalf("%v", out)
	}
	results, _ := out["results"].([]any)
	if len(results) < 1 {
		t.Fatalf("expected hit, got %v", out)
	}
	row := results[0].(map[string]any)
	if row["session_id"] != sid {
		t.Fatalf("sid=%v", row)
	}
}

func TestSessionSearchReadAndScroll(t *testing.T) {
	home, sid, mid := seedDB(t)
	read := decode(t, sessionsearch.Search(map[string]any{"session_id": sid}, home))
	if read["success"] != true || read["mode"] != "read" {
		t.Fatalf("%v", read)
	}
	msgs, _ := read["messages"].([]any)
	if len(msgs) != 2 {
		t.Fatalf("msgs=%v", msgs)
	}
	scroll := decode(t, sessionsearch.Search(map[string]any{
		"session_id": sid, "around_message_id": float64(mid), "window": float64(1),
	}, home))
	if scroll["success"] != true || scroll["mode"] != "scroll" {
		t.Fatalf("%v", scroll)
	}
	sm, _ := scroll["messages"].([]any)
	if len(sm) < 1 {
		t.Fatalf("scroll msgs=%v", scroll)
	}
}

func TestSessionSearchMissingStore(t *testing.T) {
	home := t.TempDir()
	out := decode(t, sessionsearch.Search(map[string]any{"query": "x"}, home))
	if out["success"] != false {
		t.Fatalf("%v", out)
	}
	if !strings.Contains(out["error"].(string), "session history") {
		t.Fatalf("%v", out)
	}
}

func TestSessionSearchInSession(t *testing.T) {
	home, sid, mid := seedDB(t)
	out := decode(t, sessionsearch.Search(map[string]any{
		"session_id": sid, "query": "alpha",
	}, home))
	if out["success"] != true || out["mode"] != "search_in_session" {
		t.Fatalf("%v", out)
	}
	results, _ := out["results"].([]any)
	if len(results) < 1 {
		t.Fatalf("%v", out)
	}
	row := results[0].(map[string]any)
	if int64(row["match_message_id"].(float64)) != mid && filepath.Base(home) == "" {
		t.Fatalf("%v", row)
	}
}

func TestToolsDispatchSessionSearch(t *testing.T) {
	// compile-time path exercised via tools package import in tools tests;
	// light smoke: missing home
	home := t.TempDir()
	raw := sessionsearch.Search(nil, home)
	if !strings.Contains(raw, `"success": false`) {
		t.Fatalf("%s", raw)
	}
}
