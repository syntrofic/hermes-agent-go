package tuigateway

import (
	"github.com/syntrofic/hermes-agent-go/internal/store"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDispatchSession(t *testing.T) {
	s := attachmentTestSession(t)
	s.SessionKey = "test-turns"
	s.Model = "test-model"
	s.options = map[string]any{"provider": "mock"}
	slash := func(command, want string) ownerParams {
		t.Helper()
		return ownerRPC(t, Conn{}, "slash.exec", ownerParams{"session_id": s.RuntimeID, "command": command}, want)
	}
	slash("  ", "empty command")
	if r := slash("/model", ""); r["output"] != "Current model: test-model (mock)" {
		t.Fatal(r)
	}
	if r := slash("/history", ""); r["output"] != "No conversation history yet." {
		t.Fatal(r)
	}
	if r := slash("/snapshot", ""); r["output"] != "`/snapshot` is now `/backup snapshot`." {
		t.Fatal(r)
	}
	if r := slash("/queue hello", ""); r["message"] != "hello" || r["type"] != "send" {
		t.Fatal(r)
	}
	slash("/queue", "usage: /queue <prompt>")
	if r := slash("/steer test", ""); r["notice"] != "No agent running; sent as next turn: test" {
		t.Fatal(r)
	}
	if r := slash("/init notes", ""); r["type"] != "send" || !strings.Contains(r["message"].(string), s.CWD) {
		t.Fatal(r)
	}
	slash("/retry", "no previous user message to retry")
	slash("/undo bad", "undo: invalid count 'bad' — use /undo or /undo N")
	db, err := store.Open(store.DefaultPath(s.ProfileHome))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.CreateSession(store.Session{ID: s.SessionKey, Source: "cli"}); err != nil {
		t.Fatal(err)
	}
	for i, text := range []string{"a", "one", "b", "two", "c", "three"} {
		if _, err = db.AppendMessage(store.Message{SessionID: s.SessionKey, Role: []string{"user", "assistant"}[i%2], Content: text}); err != nil {
			t.Fatal(err)
		}
	}
	s.History, err = displayHistory(db, s.SessionKey)
	if err != nil {
		t.Fatal(err)
	}
	if r := slash("/history", ""); !strings.Contains(r["output"].(string), "[Hermes #6] three") {
		t.Fatal(r)
	}
	s.AttachedImages = []string{"queued"}
	slash("/retry", "retry cannot safely reconstruct or combine attached media")
	s.AttachedImages = nil
	turn, err := db.BeginResumeTurn(s.SessionKey)
	if err != nil {
		t.Fatal(err)
	}
	slash("/undo", "session busy")
	if err := turn.Release(); err != nil {
		t.Fatal(err)
	}
	if r := slash("/retry", ""); r["message"] != "c" || r["type"] != "send" || len(s.History) != 4 {
		t.Fatal(r, len(s.History))
	}
	if r := slash("/undo 2", ""); r["message"] != "a" || r["type"] != "prefill" || !strings.Contains(r["notice"].(string), "2 turns (4 message(s))") || len(s.History) != 0 {
		t.Fatal(r, len(s.History))
	}
	if rows, err := db.ListMessages(s.SessionKey); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	var hidden int
	if err = db.SQL.QueryRow("SELECT COUNT(*) FROM messages WHERE session_id=? AND active=0", s.SessionKey).Scan(&hidden); err != nil || hidden != 6 {
		t.Fatal(hidden, err)
	}
}

func TestDispatchProfileCommands(t *testing.T) {
	s := attachmentTestSession(t)
	cfg := "quick_commands:\n  ping_me: {type: alias, target: /version}\n  wave: {type: exec, command: 'printf hello'}\n  nope: {type: exec, command: 'echo refused >&2 && exit 9'}\n  snapshot: {type: alias, target: other}\n"
	if err := os.WriteFile(filepath.Join(s.ProfileHome, "config.yaml"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	call := func(name, arg, fail string) ownerParams {
		t.Helper()
		return ownerRPC(t, Conn{}, "command.dispatch", ownerParams{"session_id": s.RuntimeID, "name": name, "arg": arg}, fail)
	}
	if r := call("/ping-me", "", ""); r["type"] != "alias" || r["target"] != "/version" {
		t.Fatal(r)
	}
	if r := call("wave", "; echo UNTRUSTED", ""); r["type"] != "exec" || r["output"] != "hello" {
		t.Fatal(r)
	}
	call("nope", "", "refused")
	if r := call("snapshot", "", ""); r["type"] != "exec" {
		t.Fatal(r)
	}
	call("unknown", "", "not a quick/plugin/bundle/skill command: unknown")
	ownerRPC(t, Conn{}, "command.dispatch", ownerParams{"name": "wave"}, "not a quick/plugin/bundle/skill command: wave")
	if r := ownerRPC(t, Conn{}, "command.dispatch", ownerParams{"name": "wave", "profile": "worker"}, ""); r["output"] != "hello" {
		t.Fatal(r)
	}
	if r := call("plan", "set up", ""); r["type"] != "send" || !strings.Contains(r["message"].(string), "Task to plan:\nset up") {
		t.Fatal(r)
	}
	for _, name := range []string{"catalogue", "summarize-me"} {
		dir := filepath.Join(s.ProfileHome, "skills", name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: "+name+"\ndescription: test\n---\n# Use "+name+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ownerRPC(t, Conn{}, "slash.exec", ownerParams{"session_id": s.RuntimeID, "command": "/catalogue"}, "skill command: use command.dispatch for /catalogue")
	if r := call("catalogue", "do it", ""); r["display"] != "/catalogue do it" || r["type"] != "skill" || !strings.Contains(r["message"].(string), "# Use catalogue") {
		t.Fatal(r)
	}
	if r := call("catalogue", "/summarize-me now", ""); r["display"] != "/catalogue /summarize-me now" || !strings.Contains(r["message"].(string), "Skills loaded: catalogue, summarize-me") {
		t.Fatal(r)
	}
	dir := filepath.Join(s.ProfileHome, "skill-bundles")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "review.yaml"), []byte("name: review\nskills: [catalogue, missing]\ninstruction: be careful\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if r := call("review", "now", ""); r["type"] != "send" || !strings.Contains(r["notice"].(string), "Skipped missing skills: missing") || !strings.Contains(r["message"].(string), "Bundle instruction: be careful") {
		t.Fatal(r)
	}
}
