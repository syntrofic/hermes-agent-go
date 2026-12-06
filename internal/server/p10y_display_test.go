package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func TestToolCallLabelsTypography(t *testing.T) {
	srv := startLoopback(t)
	home := os.Getenv("HERMES_HOME")
	db, err := store.Open(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateSession(store.Session{ID: "label-chat", Source: "cli", StartedAt: 1}); err != nil {
		t.Fatal(err)
	}
	insertUser := func() {
		t.Helper()
		if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, compacted) VALUES (?,?,?,10,1,0)`,
			"label-chat", "user", "hello"); err != nil {
			t.Fatal(err)
		}
	}
	insertUser()
	searchArgs, err := json.Marshal(map[string]any{"queries": []string{"TESTONLY weather"}})
	if err != nil {
		t.Fatal(err)
	}
	describeArgs, err := json.Marshal(map[string]any{"names": []string{"terminal"}})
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
		map[string]any{"id": "call-describe", "type": "function", "function": map[string]any{"name": "tool_describe", "arguments": string(describeArgs)}},
		map[string]any{"id": "call-bridge", "type": "function", "function": map[string]any{"name": "tool_call", "arguments": string(callArgs)}},
		map[string]any{"id": "call-term", "type": "function", "function": map[string]any{"name": "terminal", "arguments": `{"command":"ls"}`}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, tool_calls, timestamp, active, compacted) VALUES (?,?,?,?,11,1,0)`,
		"label-chat", "assistant", "", string(toolCalls)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	base := "http://" + srv.Addr()
	hdr := tokenHeader()
	code, body := get(t, base+"/api/sessions/label-chat/messages?limit=10&order=oldest", hdr)
	if code != 200 {
		t.Fatalf("messages typography %d", code)
	}
	page, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	msgs := pageMessages(t, page.(*pyval.Map))
	if len(msgs) != 2 {
		t.Fatalf("label rows %d", len(msgs))
	}
	if _, ok := msgs[0].Get("tool_call_labels"); ok {
		t.Fatal("plain rows must not invent tool_call_labels")
	}
	assertLabelTypography(t, msgs[1])

	helloID, _ := msgs[0].Get("id")
	code, body = get(t, base+"/api/sessions/label-chat/messages/around?row_id="+jsonNumber(helloID)+"&limit=10", hdr)
	if code != 200 {
		t.Fatalf("around typography %d", code)
	}
	around, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	assertLabelTypography(t, pageMessages(t, around.(*pyval.Map))[1])
}

func TestCommentaryStripFenceRedactTypography(t *testing.T) {
	srv := startLoopback(t)
	home := os.Getenv("HERMES_HOME")
	db, err := store.Open(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateSession(store.Session{ID: "hist-p10y", Source: "cli", StartedAt: 1}); err != nil {
		t.Fatal(err)
	}
	// Think-strip leftover typography: closed tool-call XML, named function
	// blocks, and an inline <function> mention that must survive.
	stripItems, err := json.Marshal([]any{
		map[string]any{
			"type": "message", "role": "assistant", "phase": "commentary",
			"content": []any{map[string]any{"type": "output_text", "text": "Keep this.<tool_call>drop me</tool_call> Still here.\n<function name=\"terminal\">ls</function>\nMention <function> in prose."}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	fenceItems, err := json.Marshal([]any{
		map[string]any{
			"type": "message", "role": "assistant", "phase": "commentary",
			"content": []any{
				map[string]any{"type": "output_text", "text": "Checking the inbox."},
				map[string]any{"type": "output_text", "text": "\n"},
				map[string]any{"type": "output_text", "text": "<memory-context>\nTESTONLY-recalled-note\n</memory-context>"},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Enable-gated commentary redaction typography uses an official bearer
	// header with a clearly fake TESTONLY value, never a realistic token shape.
	redactItems, err := json.Marshal([]any{
		map[string]any{
			"type": "message", "role": "assistant", "phase": "commentary",
			"content": []any{map[string]any{"type": "output_text", "text": "Header Authorization: Bearer TESTONLY-commentary-token end"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, compacted) VALUES (?,?,?,10,1,0)`,
		"hist-p10y", "user", "hello"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, reasoning, codex_message_items, timestamp, active, compacted) VALUES (?,?,?,?,?,11,1,0)`,
		"hist-p10y", "assistant", "", "Private summary.", string(stripItems)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, reasoning, codex_message_items, timestamp, active, compacted) VALUES (?,?,?,?,?,12,1,0)`,
		"hist-p10y", "assistant", "", "Private summary.", string(fenceItems)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, reasoning, codex_message_items, timestamp, active, compacted) VALUES (?,?,?,?,?,13,1,0)`,
		"hist-p10y", "assistant", "", "Private summary.", string(redactItems)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	base := "http://" + srv.Addr()
	hdr := tokenHeader()
	code, body := get(t, base+"/api/sessions/hist-p10y/messages?limit=10&order=oldest", hdr)
	if code != 200 {
		t.Fatalf("commentary typography %d", code)
	}
	page, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	msgs := pageMessages(t, page.(*pyval.Map))
	if len(msgs) != 4 {
		t.Fatalf("commentary rows %d", len(msgs))
	}
	assertCommentary(t, msgs[1], []any{"Keep this. Still here.\n\nMention <function> in prose."}, "Private summary.")
	if commentaryHas(msgs[1], "<tool_call>") || commentaryHas(msgs[1], `name="terminal"`) {
		t.Fatal("tool-call XML must be stripped from display_commentary")
	}
	assertCommentary(t, msgs[2], []any{"Checking the inbox."}, "Private summary.")
	if commentaryHas(msgs[2], "TESTONLY-recalled-note") || commentaryHas(msgs[2], "<memory-context>") {
		t.Fatal("memory-context blocks must be fenced out of display_commentary")
	}
	if commentaryHas(msgs[3], "TESTONLY-commentary-token") {
		t.Fatal("commentary redact typography")
	}
	if !commentaryHas(msgs[3], "Authorization: Bearer TESTON...oken") {
		t.Fatal("commentary redact typography")
	}

	helloID, _ := msgs[0].Get("id")
	code, body = get(t, base+"/api/sessions/hist-p10y/messages/around?row_id="+jsonNumber(helloID)+"&limit=10", hdr)
	if code != 200 {
		t.Fatalf("around typography %d", code)
	}
	around, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	am := pageMessages(t, around.(*pyval.Map))
	assertCommentary(t, am[2], []any{"Checking the inbox."}, "Private summary.")
	if commentaryHas(am[3], "TESTONLY-commentary-token") {
		t.Fatal("around commentary redact typography")
	}

	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("redact_secrets: false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, body = get(t, base+"/api/sessions/hist-p10y/messages?limit=10&order=oldest", hdr)
	if code != 200 {
		t.Fatalf("redact-off typography %d", code)
	}
	page, err = pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	disabled := pageMessages(t, page.(*pyval.Map))
	if !commentaryHas(disabled[3], "TESTONLY-commentary-token") {
		t.Fatal("redact_secrets false typography")
	}
}

func assertLabelTypography(t *testing.T, msg *pyval.Map) {
	t.Helper()
	raw, ok := msg.Get("tool_call_labels")
	if !ok {
		t.Fatal("missing tool_call_labels")
	}
	labels, ok := raw.(*pyval.Map)
	if !ok {
		t.Fatal("tool_call_labels typography")
	}
	if _, ok := labels.Get("call-term"); ok {
		t.Fatal("non-bridge tool_calls must not invent labels")
	}
	search := firstLabel(t, labels, "call-search")
	if v, _ := search.Get("app"); v != "Searching tools" {
		t.Fatal("tool_search label typography")
	}
	if v, _ := search.Get("action"); v != "TESTONLY weather" {
		t.Fatal("tool_search action typography")
	}
	if v, _ := search.Get("emoji"); v != "🔎" {
		t.Fatal("tool_search emoji typography")
	}
	if v, _ := search.Get("text"); v != "Searching tools · TESTONLY weather" {
		t.Fatal("tool_search text typography")
	}
	describe := firstLabel(t, labels, "call-describe")
	if v, _ := describe.Get("app"); v != "Reading tool details" {
		t.Fatal("tool_describe label typography")
	}
	if v, _ := describe.Get("action"); v != "1 tool" {
		t.Fatal("tool_describe action typography")
	}
	bridge, ok := labels.Get("call-bridge")
	if !ok {
		t.Fatal("missing tool_call labels")
	}
	arr, _ := bridge.([]any)
	if len(arr) != 2 {
		t.Fatalf("tool_call label count typography")
	}
	gh := arr[0].(*pyval.Map)
	if v, _ := gh.Get("kind"); v != "connector" {
		t.Fatal("connector kind typography")
	}
	if v, _ := gh.Get("app"); v != "GitHub" {
		t.Fatal("connector app typography")
	}
	if v, _ := gh.Get("action"); v != "list issues" {
		t.Fatal("connector action typography")
	}
	if v, _ := gh.Get("emoji"); v != "🔗" {
		t.Fatal("connector emoji typography")
	}
	mcp := arr[1].(*pyval.Map)
	if v, _ := mcp.Get("kind"); v != "mcp" {
		t.Fatal("mcp kind typography")
	}
	if v, _ := mcp.Get("app"); v != "Demo" {
		t.Fatal("mcp app typography")
	}
	if v, _ := mcp.Get("action"); v != "search" {
		t.Fatal("mcp action typography")
	}
	if v, _ := mcp.Get("emoji"); v != "🔌" {
		t.Fatal("mcp emoji typography")
	}
}

func firstLabel(t *testing.T, labels *pyval.Map, id string) *pyval.Map {
	t.Helper()
	raw, ok := labels.Get(id)
	if !ok {
		t.Fatalf("missing %s labels", id)
	}
	arr, ok := raw.([]any)
	if !ok || len(arr) == 0 {
		t.Fatalf("%s label typography", id)
	}
	m, ok := arr[0].(*pyval.Map)
	if !ok {
		t.Fatalf("%s payload typography", id)
	}
	return m
}

func commentaryHas(msg *pyval.Map, needle string) bool {
	v, ok := msg.Get("display_commentary")
	if !ok || v == nil {
		return false
	}
	return containsJSONNeedle(v, needle)
}

func containsJSONNeedle(v any, needle string) bool {
	switch t := v.(type) {
	case string:
		return len(needle) > 0 && (t == needle || stringIndex(t, needle) >= 0)
	case []any:
		for _, item := range t {
			if containsJSONNeedle(item, needle) {
				return true
			}
		}
	case *pyval.Map:
		return containsJSONNeedle(pyval.JSONDumps(t), needle)
	}
	return false
}

func stringIndex(s, needle string) int {
	for i := 0; i+len(needle) <= len(s); i++ {
		if s[i:i+len(needle)] == needle {
			return i
		}
	}
	return -1
}
