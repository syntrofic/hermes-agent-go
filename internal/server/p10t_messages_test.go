package server

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func TestSessionMessagesRequiresToken(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()

	code, body := get(t, base+"/api/sessions/any/messages", nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("want 401, got %d", code)
	}
	assertUnauthorizedTypography(t, body)
	if store.Exists(store.DefaultPath(os.Getenv("HERMES_HOME"))) {
		t.Fatal("unauthorized GET must not create state.db")
	}

	for _, path := range []string{
		"/api/sessions",
		"/api/sessions/search",
		"/api/sessions/stats",
		"/api/sessions/missing",
		"/api/config",
	} {
		code, _ = get(t, base+path, nil)
		if code != http.StatusUnauthorized {
			t.Fatalf("%s must stay token-gated: %d", path, code)
		}
	}
	code, _ = get(t, base+"/api/health", nil)
	if code != 200 {
		t.Fatalf("health broken: %d", code)
	}
	code, _ = get(t, base+"/api/config/defaults", nil)
	if code != 200 {
		t.Fatalf("defaults must stay public: %d", code)
	}
}

func TestSessionMessagesMissingStoreIs503(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()
	code, body := get(t, base+"/api/sessions/any/messages", tokenHeader())
	if code != http.StatusServiceUnavailable {
		t.Fatalf("want 503, got %d", code)
	}
	var errBody map[string]any
	if err := json.Unmarshal(body, &errBody); err != nil {
		t.Fatal(err)
	}
	if errBody["detail"] != store.SessionStoreUninitialized {
		t.Fatal("503 typography")
	}
	if store.Exists(store.DefaultPath(os.Getenv("HERMES_HOME"))) {
		t.Fatal("GET /api/sessions/{id}/messages created state.db")
	}
}

func TestSessionMessagesQueryTypography(t *testing.T) {
	srv := startLoopback(t)
	home := os.Getenv("HERMES_HOME")
	db, err := store.Open(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	now := float64(time.Now().Unix())
	if _, err := db.CreateSession(store.Session{ID: "sess-msg", Source: "cli", StartedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendMessage(store.Message{SessionID: "sess-msg", Role: "user", Content: "hello", Timestamp: now}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	base := "http://" + srv.Addr()
	hdr := tokenHeader()

	code, body := get(t, base+"/api/sessions/missing/messages", hdr)
	if code != http.StatusNotFound {
		t.Fatalf("want 404, got %d", code)
	}
	var errBody map[string]any
	if err := json.Unmarshal(body, &errBody); err != nil {
		t.Fatal(err)
	}
	if errBody["detail"] != store.SessionNotFound {
		t.Fatal("404 typography")
	}

	code, body = get(t, base+"/api/sessions/sess-msg/messages?limit=-1", hdr)
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("negative limit %d", code)
	}
	assertQueryType(t, body, "limit", "greater_than_equal")

	code, body = get(t, base+"/api/sessions/sess-msg/messages?limit=abc", hdr)
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("int parse %d", code)
	}
	assertQueryType(t, body, "limit", "int_parsing")

	code, body = get(t, base+"/api/sessions/sess-msg/messages?offset=-2", hdr)
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("negative offset %d", code)
	}
	assertQueryType(t, body, "offset", "greater_than_equal")

	code, body = get(t, base+"/api/sessions/sess-msg/messages?order=recent", hdr)
	if code != http.StatusBadRequest {
		t.Fatalf("bad order %d", code)
	}
	if err := json.Unmarshal(body, &errBody); err != nil {
		t.Fatal(err)
	}
	if errBody["detail"] != "order must be one of: oldest, latest" {
		t.Fatalf("order typography %v", errBody["detail"])
	}

	code, body = get(t, base+"/api/sessions/sess-msg/messages?include_compacted=nope", hdr)
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("bool typography %d", code)
	}
	assertQueryType(t, body, "include_compacted", "bool_parsing")

	code, body = get(t, base+"/api/sessions/sess-msg/messages?limit=1000", hdr)
	if code != 200 {
		t.Fatalf("cap typography %d", code)
	}
	page, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	pag, _ := page.(*pyval.Map).Get("pagination")
	lim, _ := pag.(*pyval.Map).Get("limit")
	if lim != int64(500) {
		t.Fatalf("limit>500 must be capped not rejected, got %v", lim)
	}

	req, err := http.NewRequest(http.MethodPost, base+"/api/sessions/sess-msg/messages", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(SessionHeaderName, fixtureToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST typography %d", resp.StatusCode)
	}
}

func TestSessionMessagesBodyTypography(t *testing.T) {
	srv := startLoopback(t)
	home := os.Getenv("HERMES_HOME")
	db, err := store.Open(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	now := float64(time.Now().Unix())
	if _, err := db.CreateSession(store.Session{ID: "sess-page", Source: "cli", StartedAt: now - 20}); err != nil {
		t.Fatal(err)
	}
	for i, text := range []string{"msg 0", "msg 1", "msg 2", "msg 3", "msg 4"} {
		if _, err := db.AppendMessage(store.Message{SessionID: "sess-page", Role: "user", Content: text, Timestamp: now - 19 + float64(i)}); err != nil {
			t.Fatal(err)
		}
	}

	// Official default hides compacted rows; include_compacted surfaces them.
	if _, err := db.CreateSession(store.Session{ID: "sess-compact", Source: "cli", StartedAt: now - 15}); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		content           string
		active, compacted int
	}{
		{"old q", 0, 1},
		{"old a", 0, 1},
		{"summary", 1, 0},
		{"live q", 1, 0},
		{"live a", 1, 0},
	} {
		if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, compacted) VALUES (?,?,?,?,?,?)`,
			"sess-compact", "user", row.content, now-14, row.active, row.compacted); err != nil {
			t.Fatal(err)
		}
	}

	// Compression lineage: GET on either id pages the tip and includes ancestors (#51058).
	if _, err := db.CreateSession(store.Session{ID: "comp-root", Source: "cli", StartedAt: now - 40}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendMessage(store.Message{SessionID: "comp-root", Role: "user", Content: "before compress", Timestamp: now - 39}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`UPDATE sessions SET end_reason='compression', ended_at=? WHERE id='comp-root'`, now-38); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateSession(store.Session{ID: "comp-tip", Source: "cli", StartedAt: now - 37, ParentID: "comp-root"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendMessage(store.Message{SessionID: "comp-tip", Role: "user", Content: "after compress", Timestamp: now - 36}); err != nil {
		t.Fatal(err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	base := "http://" + srv.Addr()
	hdr := tokenHeader()

	code, body := get(t, base+"/api/sessions/sess-page/messages", hdr)
	if code != 200 {
		t.Fatalf("default %d", code)
	}
	page, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	m := page.(*pyval.Map)
	if !keysEq(m, []string{"session_id", "profile", "messages", "pagination"}) {
		t.Fatalf("body key typography %v", m.Keys)
	}
	if v, _ := m.Get("session_id"); v != "sess-page" {
		t.Fatalf("session_id typography %v", v)
	}
	if v, _ := m.Get("profile"); v != "default" {
		t.Fatalf("profile typography %v", v)
	}
	pag, _ := m.Get("pagination")
	pm := pag.(*pyval.Map)
	if !keysEq(pm, []string{"limit", "offset", "order", "returned"}) {
		t.Fatalf("pagination key typography %v", pm.Keys)
	}
	if v, _ := pm.Get("limit"); v != int64(500) {
		t.Fatalf("default limit typography %v", v)
	}
	if v, _ := pm.Get("offset"); v != int64(0) {
		t.Fatalf("default offset typography %v", v)
	}
	if v, _ := pm.Get("order"); v != "latest" {
		t.Fatalf("default order typography %v", v)
	}
	if v, _ := pm.Get("returned"); v != int64(5) {
		t.Fatalf("default returned typography %v", v)
	}
	if got := messageContents(m); !strEq(got, []string{"msg 0", "msg 1", "msg 2", "msg 3", "msg 4"}) {
		t.Fatalf("default chronological typography %v", got)
	}
	first, _ := m.Get("messages")
	row0 := first.([]any)[0].(*pyval.Map)
	wantKeys := []string{
		"id", "session_id", "role", "content", "tool_call_id", "tool_calls", "tool_name", "effect_disposition",
		"timestamp", "token_count", "finish_reason", "reasoning", "reasoning_content", "reasoning_details",
		"codex_reasoning_items", "codex_message_items", "platform_message_id", "observed", "active", "compacted",
		"api_content", "display_kind", "display_metadata", "message_uid", "absorbed_message_uids", "tool_call_uids",
		"tool_call_uid",
	}
	if !keysEq(row0, wantKeys) {
		t.Fatalf("wire row key typography %v", row0.Keys)
	}
	if v, _ := row0.Get("active"); v != int64(1) {
		t.Fatalf("active typography %v", v)
	}
	if v, _ := row0.Get("compacted"); v != int64(0) {
		t.Fatalf("compacted typography %v", v)
	}
	if v, _ := row0.Get("observed"); v != int64(0) {
		t.Fatalf("observed typography %v", v)
	}
	if _, ok := row0.Get("display_order"); ok {
		t.Fatal("wire row must not include display_order")
	}

	code, body = get(t, base+"/api/sessions/sess-page/messages?limit=2&offset=1", hdr)
	if code != 200 {
		t.Fatalf("oldest page %d", code)
	}
	page, _ = pyval.FromJSON(body)
	m = page.(*pyval.Map)
	pag, _ = m.Get("pagination")
	pm = pag.(*pyval.Map)
	if v, _ := pm.Get("order"); v != "oldest" {
		t.Fatalf("explicit limit order typography %v", v)
	}
	if got := messageContents(m); !strEq(got, []string{"msg 1", "msg 2"}) {
		t.Fatalf("oldest page typography %v", got)
	}

	code, body = get(t, base+"/api/sessions/sess-page/messages?limit=2&offset=1&order=latest", hdr)
	if code != 200 {
		t.Fatalf("latest page %d", code)
	}
	page, _ = pyval.FromJSON(body)
	m = page.(*pyval.Map)
	if got := messageContents(m); !strEq(got, []string{"msg 2", "msg 3"}) {
		t.Fatalf("latest page typography %v", got)
	}

	code, body = get(t, base+"/api/sessions/sess-compact/messages", hdr)
	if code != 200 {
		t.Fatalf("compact default %d", code)
	}
	page, _ = pyval.FromJSON(body)
	if got := messageContents(page.(*pyval.Map)); !strEq(got, []string{"summary", "live q", "live a"}) {
		t.Fatalf("default hides compacted typography %v", got)
	}

	code, body = get(t, base+"/api/sessions/sess-compact/messages?include_compacted=true", hdr)
	if code != 200 {
		t.Fatalf("include_compacted %d", code)
	}
	page, _ = pyval.FromJSON(body)
	if got := messageContents(page.(*pyval.Map)); !strEq(got, []string{"old q", "old a", "summary", "live q", "live a"}) {
		t.Fatalf("include_compacted typography %v", got)
	}

	code, body = get(t, base+"/api/sessions/sess-compact/messages?include_compacted=true&limit=2&offset=1&order=latest", hdr)
	if code != 200 {
		t.Fatalf("compacted latest page %d", code)
	}
	page, _ = pyval.FromJSON(body)
	if got := messageContents(page.(*pyval.Map)); !strEq(got, []string{"summary", "live q"}) {
		t.Fatalf("compacted latest page typography %v", got)
	}

	for _, id := range []string{"comp-tip", "comp-root", "comp-t"} { // prefix of comp-tip is unique? comp-t matches both? comp-tip and... only comp-tip starts with comp-t? comp-tip yes, no other. Wait comp-root doesn't. prefix "comp-t" is unique for tip.
		_ = id
	}
	code, body = get(t, base+"/api/sessions/comp-tip/messages", hdr)
	if code != 200 {
		t.Fatalf("lineage tip %d", code)
	}
	page, _ = pyval.FromJSON(body)
	m = page.(*pyval.Map)
	if v, _ := m.Get("session_id"); v != "comp-tip" {
		t.Fatalf("resume tip typography %v", v)
	}
	if got := messageContents(m); !strEq(got, []string{"before compress", "after compress"}) {
		t.Fatalf("include_ancestors typography %v", got)
	}

	code, body = get(t, base+"/api/sessions/comp-root/messages", hdr)
	if code != 200 {
		t.Fatalf("lineage root %d", code)
	}
	page, _ = pyval.FromJSON(body)
	m = page.(*pyval.Map)
	if v, _ := m.Get("session_id"); v != "comp-tip" {
		t.Fatalf("resume redirect typography %v", v)
	}
	if got := messageContents(m); !strEq(got, []string{"before compress", "after compress"}) {
		t.Fatalf("resume redirect messages typography %v", got)
	}

	// Unique prefix must resolve; literal /messages must not steal list/detail/search/stats.
	code, _ = get(t, base+"/api/sessions/sess-p/messages", hdr)
	if code != 200 {
		t.Fatalf("prefix resolve %d", code)
	}
	code, _ = get(t, base+"/api/sessions/sess-page", hdr)
	if code != 200 {
		t.Fatalf("detail still works %d", code)
	}
	code, _ = get(t, base+"/api/sessions/search?q=sess-page", hdr)
	if code != 200 {
		t.Fatalf("search still works %d", code)
	}
	code, _ = get(t, base+"/api/sessions/stats", hdr)
	if code != 200 {
		t.Fatalf("stats still works %d", code)
	}
	code, _ = get(t, base+"/api/sessions", hdr)
	if code != 200 {
		t.Fatalf("list still works %d", code)
	}
}

func assertQueryType(t *testing.T, body []byte, loc, typ string) {
	t.Helper()
	var errBody map[string]any
	if err := json.Unmarshal(body, &errBody); err != nil {
		t.Fatal(err)
	}
	detail, _ := errBody["detail"].([]any)
	if len(detail) == 0 {
		t.Fatalf("missing detail typography")
	}
	item, _ := detail[0].(map[string]any)
	if item["type"] != typ {
		t.Fatalf("want type %s, got %v", typ, item["type"])
	}
	locv, _ := item["loc"].([]any)
	if len(locv) < 2 || locv[1] != loc {
		t.Fatalf("loc typography %v", locv)
	}
}

func keysEq(m *pyval.Map, want []string) bool {
	if m == nil || len(m.Keys) != len(want) {
		return false
	}
	for i, k := range want {
		if m.Keys[i] != k {
			return false
		}
	}
	return true
}

func messageContents(m *pyval.Map) []string {
	raw, _ := m.Get("messages")
	arr, _ := raw.([]any)
	var out []string
	for _, item := range arr {
		row := item.(*pyval.Map)
		v, _ := row.Get("content")
		out = append(out, v.(string))
	}
	return out
}

func strEq(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range want {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}
