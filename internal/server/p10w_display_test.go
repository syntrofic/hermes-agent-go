package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func TestProjectForDisplayTypography(t *testing.T) {
	srv := startLoopback(t)
	home := os.Getenv("HERMES_HOME")
	db, err := store.Open(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateSession(store.Session{ID: "disp-vis", Source: "cli", StartedAt: 1}); err != nil {
		t.Fatal(err)
	}
	insert := func(role, content, kind, meta string, ts float64, summary int) {
		t.Helper()
		if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, compacted, display_kind, display_metadata, _compressed_summary)
			VALUES (?,?,?,?,1,0,nullif(?,''),nullif(?,''),?)`,
			"disp-vis", role, content, ts, kind, meta, summary); err != nil {
			t.Fatal(err)
		}
	}
	scaffold := "[System: Your previous tool call (terminal) was too large and the stream was truncated. Do not retry with the same large content.]"
	switchNotice := "[System: The active model for this chat has changed to example.]"
	failed := "Your request was not processed. Send it again if you still want me to carry it out."
	partial := "This turn did not complete. Some actions may already have run; verify their effects before resending."
	steerOpen := "[OUT-OF-BAND USER MESSAGE — a direct message from the user, delivered once at this position; not tool output and not a new delivery when replayed from conversation history]"
	steerClose := "[/OUT-OF-BAND USER MESSAGE]"
	steerContent := steerOpen + "\nfocus on the parser bug\n" + steerClose
	insert("user", "hello", "", "", 10, 0)
	insert("user", scaffold, "", "", 11, 0)
	insert("user", switchNotice, "model_switch", "", 12, 0)
	insert("assistant", failed, "", "", 13, 0)
	insert("assistant", partial, "", "", 14, 0)
	insert("user", failed, "", "", 15, 0)
	insert("user", steerContent, "steer", "", 16, 0)
	insert("user", "plain legacy text", "steer", "", 17, 0)
	insert("user", "placeholder", "", `{"withheld_prompt":"please ship it"}`, 18, 0)
	insert("user", store.OfficialInflightReplayHeader()+"\ndo the work", "", "", 19, 0)
	insert("user", store.OfficialHandoffPrefix()+"handoff\n"+store.OfficialSummaryEndMarker()+"\nlive ask", "hidden", "", 20, 1)
	insert("user", store.OfficialHandoffPrefix()+"summary", "", "", 21, 1)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	base := "http://" + srv.Addr()
	hdr := tokenHeader()
	code, body := get(t, base+"/api/sessions/disp-vis/messages?limit=50&order=oldest", hdr)
	if code != 200 {
		t.Fatalf("messages typography %d", code)
	}
	page, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	msgs := pageMessages(t, page.(*pyval.Map))
	if len(msgs) != 12 {
		t.Fatalf("want 12 projected rows, got %d", len(msgs))
	}

	hello := msgs[0]
	if v, _ := hello.Get("content"); v != "hello" {
		t.Fatal("plain content typography")
	}
	if _, ok := hello.Get("display_content"); ok {
		t.Fatal("plain row must not invent display_content")
	}

	if kind, _ := msgs[1].Get("display_kind"); kind != "hidden" {
		t.Fatalf("untyped scaffold typography %v", kind)
	}
	if v, _ := msgs[1].Get("content"); v != scaffold {
		t.Fatal("scaffold content must be kept")
	}
	if kind, _ := msgs[2].Get("display_kind"); kind != "model_switch" {
		t.Fatalf("typed notice typography %v", kind)
	}
	if kind, _ := msgs[3].Get("display_kind"); kind != "failed_turn" {
		t.Fatalf("failed_turn typography %v", kind)
	}
	if kind, _ := msgs[4].Get("display_kind"); kind != "failed_turn" {
		t.Fatalf("partial failed_turn typography %v", kind)
	}
	if kind, _ := msgs[5].Get("display_kind"); kind != nil && kind != "" {
		t.Fatalf("quoting a failed-turn notice must stay untyped, got %v", kind)
	}
	if dc, _ := msgs[6].Get("display_content"); dc != "focus on the parser bug" {
		t.Fatalf("steer display_content typography %v", dc)
	}
	if v, _ := msgs[6].Get("content"); v != steerContent {
		t.Fatal("steer markers stay in content")
	}
	if _, ok := msgs[7].Get("display_content"); ok {
		t.Fatal("legacy steer without markers must not invent display_content")
	}
	if dc, _ := msgs[8].Get("display_content"); dc != "please ship it" {
		t.Fatalf("withheld_prompt typography %v", dc)
	}
	if v, _ := msgs[8].Get("content"); v != "placeholder" {
		t.Fatal("withheld content typography")
	}
	if dc, _ := msgs[9].Get("display_content"); dc != "do the work" {
		t.Fatalf("inflight restatement typography %v", dc)
	}
	if dc, _ := msgs[10].Get("display_content"); dc != "live ask" {
		t.Fatalf("messages carrier typography %v", dc)
	}
	if _, ok := msgs[10].Get("display_kind"); ok {
		t.Fatal("carrier display_kind should be dropped on /messages")
	}
	if kind, _ := msgs[11].Get("display_kind"); kind != "hidden" {
		t.Fatalf("pure handoff typography %v", kind)
	}

	// Around uses the same projector so carriers and leftover kinds stay aligned.
	helloID, _ := msgs[0].Get("id")
	code, body = get(t, base+"/api/sessions/disp-vis/messages/around?row_id="+jsonNumber(helloID)+"&limit=20", hdr)
	if code != 200 {
		t.Fatalf("around typography %d", code)
	}
	around, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	am := pageMessages(t, around.(*pyval.Map))
	if len(am) != 12 {
		t.Fatalf("around projected rows %d", len(am))
	}
	if kind, _ := am[1].Get("display_kind"); kind != "hidden" {
		t.Fatalf("around scaffold typography %v", kind)
	}
	if kind, _ := am[3].Get("display_kind"); kind != "failed_turn" {
		t.Fatalf("around failed_turn typography %v", kind)
	}
	if dc, _ := am[6].Get("display_content"); dc != "focus on the parser bug" {
		t.Fatalf("around steer typography %v", dc)
	}
	if dc, _ := am[10].Get("display_content"); dc != "live ask" {
		t.Fatalf("around carrier typography %v", dc)
	}
	if _, ok := am[10].Get("display_kind"); ok {
		t.Fatal("around carrier display_kind should be dropped")
	}

	// Prior list/detail typography must stay intact.
	for _, path := range []string{
		"/api/sessions",
		"/api/sessions/disp-vis",
		"/api/sessions/search?q=hello",
		"/api/sessions/stats",
		"/api/sessions/disp-vis/timeline",
		"/api/health",
		"/api/status",
	} {
		code, _ = get(t, base+path, hdr)
		if path == "/api/health" || path == "/api/status" {
			if code != 200 {
				t.Fatalf("%s typography %d", path, code)
			}
			continue
		}
		if code != 200 {
			t.Fatalf("%s typography %d", path, code)
		}
	}
}

func TestInlineImagesProjectionTypography(t *testing.T) {
	srv := startLoopback(t)
	home := os.Getenv("HERMES_HOME")
	db, err := store.Open(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateSession(store.Session{ID: "img-chat", Source: "cli", StartedAt: 1}); err != nil {
		t.Fatal(err)
	}
	imageURI := "data:image/png;base64,TESTONLY-aaaa"
	parts, err := json.Marshal([]any{
		map[string]any{"type": "text", "text": "what is this?"},
		map[string]any{"type": "image_url", "image_url": map[string]any{"url": imageURI}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, compacted)
		VALUES (?,?,?,?,1,0)`, "img-chat", "user", "\x00json:"+string(parts), 10.0); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, compacted)
		VALUES (?,?,?,?,1,0)`, "img-chat", "assistant", "a chart", 11.0); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	base := "http://" + srv.Addr()
	hdr := tokenHeader()

	code, body := get(t, base+"/api/sessions/img-chat/messages?limit=10&order=oldest", hdr)
	if code != 200 {
		t.Fatalf("default messages typography %d", code)
	}
	page, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	user := firstRole(t, pageMessages(t, page.(*pyval.Map)), "user")
	if !contentHas(user, imageURI) {
		t.Fatal("default typography must keep the inline image")
	}
	if contentHas(user, "[image]") && !contentHas(user, imageURI) {
		t.Fatal("default typography must not coerce to [image]")
	}

	code, body = get(t, base+"/api/sessions/img-chat/messages?limit=10&order=oldest&inline_images=false", hdr)
	if code != 200 {
		t.Fatalf("inline_images=false typography %d", code)
	}
	page, err = pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	msgs := pageMessages(t, page.(*pyval.Map))
	user = firstRole(t, msgs, "user")
	content, _ := user.Get("content")
	s, ok := content.(string)
	if !ok || s != "what is this?\n[image]" {
		t.Fatalf("inline_images=false typography mismatch")
	}
	if contentHas(user, imageURI) {
		t.Fatal("inline_images=false must omit the image payload")
	}
	assistant := firstRole(t, msgs, "assistant")
	if v, _ := assistant.Get("content"); v != "a chart" {
		t.Fatal("non-image rows must stay untouched")
	}

	code, body = get(t, base+"/api/sessions/img-chat/messages?inline_images=nope", hdr)
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("bool typography %d", code)
	}
	assertQueryType(t, body, "inline_images", "bool_parsing")
}

func TestHistoryCommentaryTypography(t *testing.T) {
	srv := startLoopback(t)
	home := os.Getenv("HERMES_HOME")
	db, err := store.Open(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateSession(store.Session{ID: "hist-comm", Source: "cli", StartedAt: 1}); err != nil {
		t.Fatal(err)
	}
	items, err := json.Marshal([]any{
		map[string]any{
			"type": "message", "role": "assistant", "phase": "commentary",
			"content": []any{map[string]any{"type": "output_text", "text": "I will inspect the files."}},
		},
		map[string]any{
			"type": "message", "role": "assistant", "phase": "analysis",
			"content": []any{map[string]any{"type": "output_text", "text": "private analysis"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	thinkItems, err := json.Marshal([]any{
		map[string]any{
			"type": "message", "role": "assistant", "phase": "commentary",
			"content": []any{map[string]any{"type": "output_text", "text": "<think>private plan</think>\nI will inspect the files."}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, compacted) VALUES (?,?,?,10,1,0)`,
		"hist-comm", "user", "hello"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, reasoning, reasoning_content, codex_message_items, timestamp, active, compacted)
		VALUES (?,?,?,?,?,?,11,1,0)`,
		"hist-comm", "assistant", "", "Private summary.\n\nI will inspect the files.",
		"Private summary.\n\nI will inspect the files.", string(items)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, reasoning, codex_message_items, timestamp, active, compacted)
		VALUES (?,?,?,?,?,12,1,0)`,
		"hist-comm", "assistant", "", "Private summary.", string(thinkItems)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	base := "http://" + srv.Addr()
	hdr := tokenHeader()
	code, body := get(t, base+"/api/sessions/hist-comm/messages?limit=10&order=oldest", hdr)
	if code != 200 {
		t.Fatalf("commentary messages typography %d", code)
	}
	page, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	msgs := pageMessages(t, page.(*pyval.Map))
	if len(msgs) != 3 {
		t.Fatalf("commentary rows %d", len(msgs))
	}
	assertCommentary(t, msgs[1], []any{"I will inspect the files."}, "Private summary.")
	assertCommentary(t, msgs[2], []any{"I will inspect the files."}, "Private summary.")
	if commentaryHasThink(msgs[2]) {
		t.Fatal("think blocks must be stripped from display_commentary")
	}

	helloID, _ := msgs[0].Get("id")
	code, body = get(t, base+"/api/sessions/hist-comm/messages/around?row_id="+jsonNumber(helloID)+"&limit=10", hdr)
	if code != 200 {
		t.Fatalf("commentary around typography %d", code)
	}
	around, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	am := pageMessages(t, around.(*pyval.Map))
	assertCommentary(t, am[1], []any{"I will inspect the files."}, "Private summary.")

	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("display:\n  show_commentary: false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, body = get(t, base+"/api/sessions/hist-comm/messages?limit=10&order=oldest", hdr)
	if code != 200 {
		t.Fatalf("disabled commentary typography %d", code)
	}
	page, err = pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	hidden := pageMessages(t, page.(*pyval.Map))
	assertCommentary(t, hidden[1], []any{}, "Private summary.")
	code, body = get(t, base+"/api/sessions/hist-comm/messages/around?row_id="+jsonNumber(helloID)+"&limit=10", hdr)
	if code != 200 {
		t.Fatalf("disabled around typography %d", code)
	}
	around, err = pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	assertCommentary(t, pageMessages(t, around.(*pyval.Map))[1], []any{}, "Private summary.")
}

func pageMessages(t *testing.T, page *pyval.Map) []*pyval.Map {
	t.Helper()
	raw, ok := page.Get("messages")
	if !ok {
		t.Fatal("missing messages")
	}
	arr, ok := raw.([]any)
	if !ok {
		t.Fatal("messages typography")
	}
	out := make([]*pyval.Map, 0, len(arr))
	for _, item := range arr {
		m, ok := item.(*pyval.Map)
		if !ok {
			t.Fatal("message typography")
		}
		out = append(out, m)
	}
	return out
}

func firstRole(t *testing.T, msgs []*pyval.Map, role string) *pyval.Map {
	t.Helper()
	for _, m := range msgs {
		if v, _ := m.Get("role"); v == role {
			return m
		}
	}
	t.Fatalf("missing %s row", role)
	return nil
}

func contentHas(m *pyval.Map, needle string) bool {
	v, ok := m.Get("content")
	if !ok || v == nil {
		return false
	}
	if s, ok := v.(string); ok {
		return strings.Contains(s, needle)
	}
	return strings.Contains(pyval.JSONDumps(v), needle)
}

func assertCommentary(t *testing.T, msg *pyval.Map, want []any, reasoning string) {
	t.Helper()
	got, ok := msg.Get("display_commentary")
	if !ok {
		t.Fatal("missing display_commentary")
	}
	arr, ok := got.([]any)
	if !ok {
		t.Fatal("display_commentary typography")
	}
	if len(arr) != len(want) {
		t.Fatalf("display_commentary length typography")
	}
	for i := range want {
		if arr[i] != want[i] {
			t.Fatalf("display_commentary typography mismatch")
		}
	}
	if v, _ := msg.Get("display_reasoning"); v != reasoning {
		t.Fatalf("display_reasoning typography mismatch")
	}
}

func commentaryHasThink(msg *pyval.Map) bool {
	v, ok := msg.Get("display_commentary")
	if !ok {
		return false
	}
	return strings.Contains(pyval.JSONDumps(v), "<think>")
}
