package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func TestServeMessagesSkinToolEmojisTypography(t *testing.T) {
	srv := startLoopback(t)
	home := os.Getenv("HERMES_HOME")
	db, err := store.Open(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateSession(store.Session{ID: "skin-emoji-chat", Source: "cli", StartedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, compacted) VALUES (?,?,?,10,1,0)`,
		"skin-emoji-chat", "user", "hello"); err != nil {
		t.Fatal(err)
	}
	searchArgs, err := json.Marshal(map[string]any{"queries": []string{"TESTONLY weather"}})
	if err != nil {
		t.Fatal(err)
	}
	callArgs, err := json.Marshal(map[string]any{"calls": []any{
		map[string]any{"name": "connectors__github__list_issues"},
		map[string]any{"name": "mcp__demo__search"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	toolCalls, err := json.Marshal([]any{
		map[string]any{"id": "call-search", "type": "function", "function": map[string]any{"name": "tool_search", "arguments": string(searchArgs)}},
		map[string]any{"id": "call-bridge", "type": "function", "function": map[string]any{"name": "tool_call", "arguments": string(callArgs)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, tool_calls, timestamp, active, compacted) VALUES (?,?,?,?,11,1,0)`,
		"skin-emoji-chat", "assistant", "", string(toolCalls)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	base := "http://" + srv.Addr()
	hdr := tokenHeader()

	// Official built-in default skin: tool_emojis {}. HTTP keeps built-in BRIDGE emojis.
	code, body := get(t, base+"/api/sessions/skin-emoji-chat/messages?limit=10&order=oldest", hdr)
	if code != http.StatusOK {
		t.Fatalf("default-skin messages typography %d", code)
	}
	assertHTTPLabelEmoji(t, body, "call-search", "🔎")
	assertHTTPBridgeEmojis(t, body, "🔗", "🔌")

	helloID := firstMessageID(t, body)
	code, aroundBody := get(t, base+"/api/sessions/skin-emoji-chat/messages/around?row_id="+helloID+"&limit=10", hdr)
	if code != http.StatusOK {
		t.Fatalf("default-skin around typography %d", code)
	}
	assertHTTPLabelEmoji(t, aroundBody, "call-search", "🔎")

	// Fixture user skin for the configured name (official load_skin user-file-first).
	// Not a skins directory scan and not a theme-switch RPC.
	skins := filepath.Join(home, "skins")
	if !withinRoot(home, skins) {
		t.Fatal("fixture skins path escaped the process home")
	}
	if err := os.MkdirAll(skins, 0o700); err != nil {
		t.Fatal(err)
	}
	skinYAML := []byte("name: default\n" +
		"tool_emojis:\n" +
		"  tool_search: \"🧪\"\n" +
		"  connectors__github__list_issues: \"⚔\"\n" +
		"  mcp__demo__search: \"🛠\"\n")
	if err := os.WriteFile(filepath.Join(skins, "default.yaml"), skinYAML, 0o600); err != nil {
		t.Fatal(err)
	}

	code, body = get(t, base+"/api/sessions/skin-emoji-chat/messages?limit=10&order=oldest", hdr)
	if code != http.StatusOK {
		t.Fatalf("fixture-skin messages typography %d", code)
	}
	assertHTTPLabelEmoji(t, body, "call-search", "🧪")
	assertHTTPBridgeEmojis(t, body, "⚔", "🛠")
	assertHTTPLabelField(t, body, "call-search", "app", "Searching tools")
	assertHTTPLabelField(t, body, "call-search", "action", "TESTONLY weather")

	code, aroundBody = get(t, base+"/api/sessions/skin-emoji-chat/messages/around?row_id="+helloID+"&limit=10", hdr)
	if code != http.StatusOK {
		t.Fatalf("fixture-skin around typography %d", code)
	}
	assertHTTPLabelEmoji(t, aroundBody, "call-search", "🧪")
	assertHTTPBridgeEmojis(t, aroundBody, "⚔", "🛠")

	// Other read-only routes stay healthy.
	code, _ = get(t, base+"/api/sessions", hdr)
	if code != http.StatusOK {
		t.Fatalf("sessions list typography %d", code)
	}
	code, _ = get(t, base+"/api/health", nil)
	if code != http.StatusOK {
		t.Fatalf("health typography %d", code)
	}
}

func TestServeMessagesNamedSkinFileTypography(t *testing.T) {
	srv := startLoopback(t)
	home := os.Getenv("HERMES_HOME")
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("display:\n  skin: testonly-skin\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	skins := filepath.Join(home, "skins")
	if err := os.MkdirAll(skins, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skins, "testonly-skin.yaml"), []byte(
		"name: testonly-skin\ntool_emojis:\n  tool_search: \"🎯\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateSession(store.Session{ID: "named-skin-chat", Source: "cli", StartedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, compacted) VALUES (?,?,?,10,1,0)`,
		"named-skin-chat", "user", "hi"); err != nil {
		t.Fatal(err)
	}
	searchArgs, _ := json.Marshal(map[string]any{"queries": []string{"TESTONLY"}})
	toolCalls, _ := json.Marshal([]any{
		map[string]any{"id": "call-search", "type": "function", "function": map[string]any{"name": "tool_search", "arguments": string(searchArgs)}},
	})
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, tool_calls, timestamp, active, compacted) VALUES (?,?,?,?,11,1,0)`,
		"named-skin-chat", "assistant", "", string(toolCalls)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	code, body := get(t, "http://"+srv.Addr()+"/api/sessions/named-skin-chat/messages?limit=10&order=oldest", tokenHeader())
	if code != http.StatusOK {
		t.Fatalf("named skin typography %d", code)
	}
	assertHTTPLabelEmoji(t, body, "call-search", "🎯")
}

func firstMessageID(t *testing.T, body []byte) string {
	t.Helper()
	page, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	msgs := pageMessages(t, page.(*pyval.Map))
	if len(msgs) == 0 {
		t.Fatal("missing messages")
	}
	id, _ := msgs[0].Get("id")
	return jsonNumber(id)
}

func assertHTTPLabelEmoji(t *testing.T, body []byte, callID, want string) {
	t.Helper()
	assertHTTPLabelField(t, body, callID, "emoji", want)
}

func assertHTTPLabelField(t *testing.T, body []byte, callID, key, want string) {
	t.Helper()
	label := httpFirstLabel(t, body, callID)
	if v, _ := label.Get(key); v != want {
		t.Fatalf("%s.%s typography: want %q got %v", callID, key, want, v)
	}
}

func assertHTTPBridgeEmojis(t *testing.T, body []byte, want0, want1 string) {
	t.Helper()
	page, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	msgs := pageMessages(t, page.(*pyval.Map))
	var asst *pyval.Map
	for _, m := range msgs {
		if role, _ := m.Get("role"); role == "assistant" {
			asst = m
			break
		}
	}
	if asst == nil {
		t.Fatal("missing assistant row")
	}
	raw, ok := asst.Get("tool_call_labels")
	if !ok {
		t.Fatal("missing tool_call_labels")
	}
	labels := raw.(*pyval.Map)
	bridge, ok := labels.Get("call-bridge")
	if !ok {
		t.Fatal("missing call-bridge")
	}
	arr := bridge.([]any)
	if len(arr) != 2 {
		t.Fatalf("bridge label count %d", len(arr))
	}
	if v, _ := arr[0].(*pyval.Map).Get("emoji"); v != want0 {
		t.Fatalf("bridge[0] emoji typography want %q got %v", want0, v)
	}
	if v, _ := arr[1].(*pyval.Map).Get("emoji"); v != want1 {
		t.Fatalf("bridge[1] emoji typography want %q got %v", want1, v)
	}
}

func httpFirstLabel(t *testing.T, body []byte, callID string) *pyval.Map {
	t.Helper()
	page, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	msgs := pageMessages(t, page.(*pyval.Map))
	var asst *pyval.Map
	for _, m := range msgs {
		if role, _ := m.Get("role"); role == "assistant" {
			asst = m
			break
		}
	}
	if asst == nil {
		t.Fatal("missing assistant row")
	}
	raw, ok := asst.Get("tool_call_labels")
	if !ok {
		t.Fatal("missing tool_call_labels")
	}
	labels := raw.(*pyval.Map)
	entry, ok := labels.Get(callID)
	if !ok {
		t.Fatalf("missing %s", callID)
	}
	arr, ok := entry.([]any)
	if !ok || len(arr) == 0 {
		t.Fatalf("%s typography", callID)
	}
	return arr[0].(*pyval.Map)
}
