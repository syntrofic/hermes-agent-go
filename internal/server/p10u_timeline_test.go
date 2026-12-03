package server

import (
	"encoding/json"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func TestSessionTimelineRequiresToken(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()

	code, body := get(t, base+"/api/sessions/any/timeline", nil)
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
		"/api/sessions/missing/messages",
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
}

func TestSessionTimelineMissingStoreIs503(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()
	code, body := get(t, base+"/api/sessions/any/timeline", tokenHeader())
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
		t.Fatal("GET /api/sessions/{id}/timeline created state.db")
	}
}

func TestSessionTimelineQueryTypography(t *testing.T) {
	srv := startLoopback(t)
	home := os.Getenv("HERMES_HOME")
	db, err := store.Open(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	now := float64(time.Now().Unix())
	if _, err := db.CreateSession(store.Session{ID: "timeline-root", Source: "cli", StartedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendMessage(store.Message{SessionID: "timeline-root", Role: "user", Content: "hello", Timestamp: now}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	base := "http://" + srv.Addr()
	hdr := tokenHeader()

	code, body := get(t, base+"/api/sessions/absent/timeline", hdr)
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

	// Official jump addresses are exact ids, never unique-prefix guesses
	// (timeline-ro is a prefix of timeline-root).
	code, body = get(t, base+"/api/sessions/timeline-ro/timeline", hdr)
	if code != http.StatusNotFound {
		t.Fatalf("prefix must 404, got %d", code)
	}
	if err := json.Unmarshal(body, &errBody); err != nil {
		t.Fatal(err)
	}
	if errBody["detail"] != store.SessionNotFound {
		t.Fatal("prefix 404 typography")
	}

	code, body = get(t, base+"/api/sessions/timeline-root/timeline?limit=0", hdr)
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("limit ge typography %d", code)
	}
	assertQueryType(t, body, "limit", "greater_than_equal")

	code, body = get(t, base+"/api/sessions/timeline-root/timeline?limit=501", hdr)
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("limit le typography %d", code)
	}
	assertQueryType(t, body, "limit", "less_than_equal")

	code, body = get(t, base+"/api/sessions/timeline-root/timeline?limit=abc", hdr)
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("limit parse typography %d", code)
	}
	assertQueryType(t, body, "limit", "int_parsing")

	code, body = get(t, base+"/api/sessions/timeline-root/timeline?after_row_id=-1", hdr)
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("after_row_id typography %d", code)
	}
	assertQueryType(t, body, "after_row_id", "greater_than_equal")

	req, err := http.NewRequest(http.MethodPost, base+"/api/sessions/timeline-root/timeline", nil)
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

func TestSessionTimelineBodyTypography(t *testing.T) {
	srv := startLoopback(t)
	home := os.Getenv("HERMES_HOME")
	db, err := store.Open(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateSession(store.Session{ID: "timeline-root", Source: "cli", StartedAt: 1}); err != nil {
		t.Fatal(err)
	}
	// Human prompts only; tool/assistant payloads must not appear. Whitespace
	// is collapsed; long previews clip to 120 runes with a typographic ellipsis.
	if _, err := db.AppendMessage(store.Message{SessionID: "timeline-root", Role: "user", Content: " First\n  prompt ", Timestamp: 200}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendMessage(store.Message{SessionID: "timeline-root", Role: "assistant", Content: "answer", Timestamp: 201,
		ToolCalls: `[{"id":"tool-1","function":{"name":"terminal","arguments":"secret tool payloadSECRETTOOLPAYLOAD"}}]`}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendMessage(store.Message{SessionID: "timeline-root", Role: "tool", Content: "secret tool payloadSECRETTOOLPAYLOAD", Timestamp: 202, ToolCallID: "tool-1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendMessage(store.Message{SessionID: "timeline-root", Role: "user", Content: strings.Repeat("é", 150), Timestamp: 100}); err != nil {
		t.Fatal(err)
	}

	// DISPLAY set: compacted human prompts stay; rewind/hidden/synthetic/continuation do not.
	if _, err := db.CreateSession(store.Session{ID: "timeline-vis", Source: "cli", StartedAt: 2}); err != nil {
		t.Fatal(err)
	}
	insertTL := func(content string, ts float64, role string, active, compacted int, kind string, summary int) {
		t.Helper()
		if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, compacted, display_kind, _compressed_summary)
			VALUES (?,?,?,?,?,?,nullif(?,''),?)`, "timeline-vis", role, content, ts, active, compacted, kind, summary); err != nil {
			t.Fatal(err)
		}
	}
	insertTL("old ask", 10, "user", 0, 1, "", 0)
	insertTL("old answer", 11, "assistant", 0, 1, "", 0)
	insertTL("retained ask", 12, "user", 1, 0, "", 0)
	insertTL(store.OfficialHandoffPrefix()+"summary", 13, "user", 1, 0, "", 1)
	insertTL("hidden ask", 14, "user", 1, 0, "hidden", 0)
	insertTL("Continue from the compressed conversation context above. This marker exists because no human user turn was available.", 15, "user", 1, 0, "", 0)
	insertTL("[IMPORTANT: Background process 12 completed]", 16, "user", 1, 0, "", 0)
	insertTL("[ASYNC DELEGATION BATCH COMPLETE] completed", 17, "user", 1, 0, "", 0)
	insertTL("A background subagent you dispatched earlier has finished.", 18, "user", 1, 0, "", 0)
	insertTL(store.OfficialHandoffPrefix()+"handoff\n"+store.OfficialSummaryEndMarker()+"\nlive ask", 19, "user", 1, 0, "hidden", 1)
	insertTL("rewound ask", 20, "user", 0, 0, "", 0)

	// Compression lineage: GET on the parent redirects to the tip.
	if _, err := db.CreateSession(store.Session{ID: "comp-root", Source: "cli", StartedAt: 30}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`UPDATE sessions SET end_reason='compression', ended_at=? WHERE id='comp-root'`, 31.0); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateSession(store.Session{ID: "comp-tip", Source: "cli", StartedAt: 32, ParentID: "comp-root"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendMessage(store.Message{SessionID: "comp-tip", Role: "user", Content: "tip ask", Timestamp: 33}); err != nil {
		t.Fatal(err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	base := "http://" + srv.Addr()
	hdr := tokenHeader()

	code, body := get(t, base+"/api/sessions/timeline-root/timeline?limit=1", hdr)
	if code != 200 {
		t.Fatalf("first page %d", code)
	}
	if strings.Contains(string(body), "secret tool payload") || strings.Contains(string(body), "SECRETTOOLPAYLOAD") {
		t.Fatal("timeline leaked tool payload")
	}
	page, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	m := page.(*pyval.Map)
	if !keysEq(m, []string{"session_id", "profile", "entries", "pagination"}) {
		t.Fatalf("body key typography %v", m.Keys)
	}
	if v, _ := m.Get("session_id"); v != "timeline-root" {
		t.Fatalf("session_id typography %v", v)
	}
	if v, _ := m.Get("profile"); v != "default" {
		t.Fatalf("profile typography %v", v)
	}
	entries, _ := m.Get("entries")
	arr := entries.([]any)
	if len(arr) != 1 {
		t.Fatalf("first page returned %d", len(arr))
	}
	e0 := arr[0].(*pyval.Map)
	if !keysEq(e0, []string{"row_id", "preview", "timestamp"}) {
		t.Fatalf("entry key typography %v", e0.Keys)
	}
	if v, _ := e0.Get("preview"); v != "First prompt" {
		t.Fatalf("whitespace typography %v", v)
	}
	if v, _ := e0.Get("timestamp"); v != float64(200) && v != int64(200) {
		t.Fatalf("timestamp typography %v", v)
	}
	pag, _ := m.Get("pagination")
	pm := pag.(*pyval.Map)
	if !keysEq(pm, []string{"limit", "after_row_id", "returned", "total", "has_more", "next_cursor"}) {
		t.Fatalf("pagination key typography %v", pm.Keys)
	}
	if v, _ := pm.Get("limit"); v != int64(1) {
		t.Fatalf("limit typography %v", v)
	}
	if v, _ := pm.Get("after_row_id"); v != int64(0) {
		t.Fatalf("after_row_id typography %v", v)
	}
	if v, _ := pm.Get("returned"); v != int64(1) {
		t.Fatalf("returned typography %v", v)
	}
	if v, _ := pm.Get("total"); v != int64(2) {
		t.Fatalf("total typography %v", v)
	}
	if v, _ := pm.Get("has_more"); v != true {
		t.Fatalf("has_more typography %v", v)
	}
	cursor, ok := pm.Get("next_cursor")
	if !ok || cursor == nil {
		t.Fatal("next_cursor typography")
	}

	code, body = get(t, base+"/api/sessions/timeline-root/timeline?limit=1&after_row_id="+jsonNumber(cursor), hdr)
	if code != 200 {
		t.Fatalf("second page %d", code)
	}
	page, _ = pyval.FromJSON(body)
	m = page.(*pyval.Map)
	entries, _ = m.Get("entries")
	arr = entries.([]any)
	if len(arr) != 1 {
		t.Fatalf("second page returned %d", len(arr))
	}
	preview, _ := arr[0].(*pyval.Map).Get("preview")
	p, _ := preview.(string)
	if utf8.RuneCountInString(p) != 120 {
		t.Fatalf("clip typography len=%d", utf8.RuneCountInString(p))
	}
	if !strings.HasSuffix(p, "…") {
		t.Fatalf("ellipsis typography %q", p[len(p)-3:])
	}
	pag, _ = m.Get("pagination")
	pm = pag.(*pyval.Map)
	if v, _ := pm.Get("has_more"); v != false {
		t.Fatalf("last page has_more typography %v", v)
	}
	if v, _ := pm.Get("next_cursor"); v != nil {
		t.Fatalf("last page next_cursor typography %v", v)
	}

	code, body = get(t, base+"/api/sessions/timeline-root/timeline?after_row_id=99999", hdr)
	if code != 200 {
		t.Fatalf("empty cursor page %d", code)
	}
	page, _ = pyval.FromJSON(body)
	m = page.(*pyval.Map)
	entries, _ = m.Get("entries")
	if len(entries.([]any)) != 0 {
		t.Fatalf("empty cursor entries typography")
	}
	pag, _ = m.Get("pagination")
	pm = pag.(*pyval.Map)
	if v, _ := pm.Get("total"); v != int64(2) {
		t.Fatalf("empty cursor total typography %v", v)
	}
	if v, _ := pm.Get("has_more"); v != false {
		t.Fatalf("empty cursor has_more typography %v", v)
	}

	code, body = get(t, base+"/api/sessions/timeline-vis/timeline", hdr)
	if code != 200 {
		t.Fatalf("visibility %d", code)
	}
	page, _ = pyval.FromJSON(body)
	if got := timelinePreviews(page.(*pyval.Map)); !strEq(got, []string{"old ask", "retained ask", "live ask"}) {
		t.Fatalf("visibility typography %v", got)
	}

	code, body = get(t, base+"/api/sessions/comp-root/timeline", hdr)
	if code != 200 {
		t.Fatalf("resume root %d", code)
	}
	page, _ = pyval.FromJSON(body)
	m = page.(*pyval.Map)
	if v, _ := m.Get("session_id"); v != "comp-tip" {
		t.Fatalf("resume typography %v", v)
	}
	if got := timelinePreviews(m); !strEq(got, []string{"tip ask"}) {
		t.Fatalf("resume entries typography %v", got)
	}

	// Existing routes must not be stolen.
	code, _ = get(t, base+"/api/sessions/timeline-root/messages", hdr)
	if code != 200 {
		t.Fatalf("messages still works %d", code)
	}
	code, _ = get(t, base+"/api/sessions/timeline-root", hdr)
	if code != 200 {
		t.Fatalf("detail still works %d", code)
	}
	code, _ = get(t, base+"/api/sessions/search?q=timeline-root", hdr)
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

func timelinePreviews(m *pyval.Map) []string {
	raw, _ := m.Get("entries")
	arr, _ := raw.([]any)
	var out []string
	for _, item := range arr {
		row := item.(*pyval.Map)
		v, _ := row.Get("preview")
		out = append(out, v.(string))
	}
	return out
}

func jsonNumber(v any) string {
	switch n := v.(type) {
	case int64:
		return strconv.FormatInt(n, 10)
	case int:
		return strconv.Itoa(n)
	case float64:
		return strconv.FormatInt(int64(n), 10)
	default:
		return "0"
	}
}
