package tools_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/store"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

func TestDispatchSessionSearchBrowse(t *testing.T) {
	home := t.TempDir()
	db, err := store.Open(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	s, err := db.CreateSession(store.Session{Source: "cli", Title: "Dispatch"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendMessage(store.Message{SessionID: s.ID, Role: "user", Content: "hello dispatch"}); err != nil {
		t.Fatal(err)
	}
	db.Close()

	raw := tools.Dispatch("session_search", `{}`, tools.Env{HermesHome: home})
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatal(err)
	}
	if m["success"] != true || m["mode"] != "browse" {
		t.Fatalf("%v", m)
	}
	if !strings.Contains(raw, s.ID) {
		t.Fatalf("missing sid in %s", raw)
	}
}
