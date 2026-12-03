package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func TestSessionAroundRequiresToken(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()

	code, body := get(t, base+"/api/sessions/any/messages/around?row_id=1", nil)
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
		"/api/sessions/missing/timeline",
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

func TestSessionAroundMissingStoreIs503(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()
	code, body := get(t, base+"/api/sessions/any/messages/around?row_id=1", tokenHeader())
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
		t.Fatal("GET /api/sessions/{id}/messages/around created state.db")
	}
}

func TestSessionAroundQueryTypography(t *testing.T) {
	srv := startLoopback(t)
	home := os.Getenv("HERMES_HOME")
	db, err := store.Open(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateSession(store.Session{ID: "around-root", Source: "cli", StartedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendMessage(store.Message{SessionID: "around-root", Role: "user", Content: "hello", Timestamp: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendMessage(store.Message{SessionID: "around-root", Role: "assistant", Content: "hi", Timestamp: 3}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	base := "http://" + srv.Addr()
	hdr := tokenHeader()

	code, body := get(t, base+"/api/sessions/around-root/messages/around", hdr)
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("missing row_id %d", code)
	}
	assertQueryType(t, body, "row_id", "missing")

	code, body = get(t, base+"/api/sessions/around-root/messages/around?row_id=0", hdr)
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("row_id ge typography %d", code)
	}
	assertQueryType(t, body, "row_id", "greater_than_equal")

	code, body = get(t, base+"/api/sessions/around-root/messages/around?row_id=1&limit=0", hdr)
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("limit ge typography %d", code)
	}
	assertQueryType(t, body, "limit", "greater_than_equal")

	code, body = get(t, base+"/api/sessions/around-root/messages/around?row_id=1&limit=121", hdr)
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("limit le typography %d", code)
	}
	assertQueryType(t, body, "limit", "less_than_equal")

	code, body = get(t, base+"/api/sessions/absent/messages/around?row_id=1", hdr)
	if code != http.StatusNotFound {
		t.Fatalf("session 404 %d", code)
	}
	var errBody map[string]any
	if err := json.Unmarshal(body, &errBody); err != nil {
		t.Fatal(err)
	}
	if errBody["detail"] != store.SessionNotFound {
		t.Fatal("session 404 typography")
	}

	// Official jump addresses are exact ids, never prefix guesses.
	code, body = get(t, base+"/api/sessions/around-ro/messages/around?row_id=1", hdr)
	if code != http.StatusNotFound {
		t.Fatalf("prefix must 404, got %d", code)
	}
	if err := json.Unmarshal(body, &errBody); err != nil {
		t.Fatal(err)
	}
	if errBody["detail"] != store.SessionNotFound {
		t.Fatal("prefix 404 typography")
	}

	code, body = get(t, base+"/api/sessions/around-root/messages/around?row_id=99999", hdr)
	if code != http.StatusNotFound {
		t.Fatalf("prompt 404 %d", code)
	}
	if err := json.Unmarshal(body, &errBody); err != nil {
		t.Fatal(err)
	}
	if errBody["detail"] != store.PromptNotFound {
		t.Fatal("prompt 404 typography")
	}

	req, err := http.NewRequest(http.MethodPost, base+"/api/sessions/around-root/messages/around?row_id=1", nil)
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

func TestSessionAroundBodyTypography(t *testing.T) {
	srv := startLoopback(t)
	home := os.Getenv("HERMES_HOME")
	db, err := store.Open(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateSession(store.Session{ID: "around-vis", Source: "cli", StartedAt: 1}); err != nil {
		t.Fatal(err)
	}
	insert := func(sid, role, content string, ts float64, active, compacted int, kind string, summary int) {
		t.Helper()
		if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, compacted, display_kind, _compressed_summary)
			VALUES (?,?,?,?,?,?,nullif(?,''),?)`, sid, role, content, ts, active, compacted, kind, summary); err != nil {
			t.Fatal(err)
		}
	}
	insert("around-vis", "user", "old ask", 10, 0, 1, "", 0)
	insert("around-vis", "assistant", "old answer", 11, 0, 1, "", 0)
	insert("around-vis", "user", store.OfficialHandoffPrefix()+"summary", 12, 1, 0, "", 1)
	insert("around-vis", "user", "retained ask", 13, 1, 0, "", 0)
	insert("around-vis", "assistant", "retained answer", 14, 1, 0, "", 0)
	insert("around-vis", "user", "hidden ask", 15, 1, 0, "hidden", 0)
	insert("around-vis", "user", "Continue from the compressed conversation context above. This marker exists because no human user turn was available.", 16, 1, 0, "", 0)
	insert("around-vis", "user", store.OfficialHandoffPrefix()+"handoff\n"+store.OfficialSummaryEndMarker()+"\nlive ask", 17, 1, 0, "hidden", 1)
	insert("around-vis", "assistant", "live answer", 18, 1, 0, "", 0)
	insert("around-vis", "user", "rewound ask", 19, 0, 0, "", 0)

	// Compression lineage: around on the parent redirects to the tip.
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
	for i := 0; i < 130; i++ {
		if _, err := db.AppendMessage(store.Message{SessionID: "comp-tip", Role: "assistant", Content: fmt.Sprintf("step %d", i), Timestamp: 34 + float64(i)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.AppendMessage(store.Message{SessionID: "comp-tip", Role: "user", Content: "last ask", Timestamp: 200}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendMessage(store.Message{SessionID: "comp-tip", Role: "assistant", Content: "last answer", Timestamp: 201}); err != nil {
		t.Fatal(err)
	}

	if _, err := db.CreateSession(store.Session{ID: "foreign", Source: "cli", StartedAt: 50}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendMessage(store.Message{SessionID: "foreign", Role: "user", Content: "foreign ask", Timestamp: 51}); err != nil {
		t.Fatal(err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	base := "http://" + srv.Addr()
	hdr := tokenHeader()

	code, body := get(t, base+"/api/sessions/around-vis/timeline", hdr)
	if code != 200 {
		t.Fatalf("timeline %d", code)
	}
	tl, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	previews := timelinePreviews(tl.(*pyval.Map))
	if !strEq(previews, []string{"old ask", "retained ask", "live ask"}) {
		t.Fatalf("timeline alignment typography %v", previews)
	}
	entries, _ := tl.(*pyval.Map).Get("entries")
	arr := entries.([]any)
	retainedID, _ := arr[1].(*pyval.Map).Get("row_id")
	liveID, _ := arr[2].(*pyval.Map).Get("row_id")

	code, body = get(t, base+"/api/sessions/around-vis/messages/around?row_id="+jsonNumber(retainedID)+"&limit=2", hdr)
	if code != 200 {
		t.Fatalf("retained jump %d", code)
	}
	page, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	m := page.(*pyval.Map)
	if !keysEq(m, []string{"session_id", "profile", "messages", "pagination"}) {
		t.Fatalf("body key typography %v", m.Keys)
	}
	if v, _ := m.Get("session_id"); v != "around-vis" {
		t.Fatalf("session_id typography %v", v)
	}
	if v, _ := m.Get("profile"); v != "default" {
		t.Fatalf("profile typography %v", v)
	}
	if got := messageContents(m); !strEq(got, []string{"retained ask", "retained answer"}) {
		t.Fatalf("jump contents typography %v", got)
	}
	pag, _ := m.Get("pagination")
	pm := pag.(*pyval.Map)
	if !keysEq(pm, []string{"row_id", "limit", "returned", "order", "offset", "total", "has_older", "has_newer"}) {
		t.Fatalf("pagination key typography %v", pm.Keys)
	}
	if v, _ := pm.Get("order"); v != "oldest" {
		t.Fatalf("order typography %v", v)
	}
	if v, _ := pm.Get("limit"); v != int64(2) {
		t.Fatalf("limit typography %v", v)
	}
	if v, _ := pm.Get("returned"); v != int64(2) {
		t.Fatalf("returned typography %v", v)
	}
	if v, _ := pm.Get("has_older"); v != true {
		t.Fatalf("has_older typography %v", v)
	}
	if v, _ := pm.Get("has_newer"); v != true {
		t.Fatalf("has_newer typography %v", v)
	}
	if v, _ := pm.Get("row_id"); v != retainedID {
		t.Fatalf("pagination row_id typography %v", v)
	}

	code, body = get(t, base+"/api/sessions/around-vis/messages/around?row_id="+jsonNumber(liveID), hdr)
	if code != 200 {
		t.Fatalf("live jump %d", code)
	}
	page, _ = pyval.FromJSON(body)
	m = page.(*pyval.Map)
	msgs, _ := m.Get("messages")
	msgArr := msgs.([]any)
	if len(msgArr) < 2 {
		t.Fatalf("live jump returned %d", len(msgArr))
	}
	first := msgArr[0].(*pyval.Map)
	if v, _ := first.Get("display_content"); v != "live ask" {
		t.Fatalf("display_content typography %v", v)
	}
	if _, ok := first.Get("display_kind"); ok {
		t.Fatal("carrier display_kind should be dropped")
	}
	if v, _ := msgArr[1].(*pyval.Map).Get("content"); v != "live answer" {
		t.Fatalf("live answer typography %v", v)
	}
	pag, _ = m.Get("pagination")
	pm = pag.(*pyval.Map)
	if v, _ := pm.Get("has_newer"); v != false {
		t.Fatalf("live has_newer typography %v", v)
	}

	// Assistant / rewind / foreign anchors are Prompt not found, not a session 404.
	code, body = get(t, base+"/api/sessions/around-vis/timeline", hdr)
	// Use retained answer id = retained prompt id is user; get assistant by jumping and reading second message id
	code, body = get(t, base+"/api/sessions/around-vis/messages/around?row_id="+jsonNumber(retainedID)+"&limit=2", hdr)
	page, _ = pyval.FromJSON(body)
	ansID, _ := page.(*pyval.Map).M["messages"].([]any)[1].(*pyval.Map).Get("id")
	code, body = get(t, base+"/api/sessions/around-vis/messages/around?row_id="+jsonNumber(ansID), hdr)
	if code != http.StatusNotFound {
		t.Fatalf("assistant anchor %d", code)
	}
	var errBody map[string]any
	if err := json.Unmarshal(body, &errBody); err != nil {
		t.Fatal(err)
	}
	if errBody["detail"] != store.PromptNotFound {
		t.Fatal("assistant prompt typography")
	}

	code, body = get(t, base+"/api/sessions/comp-root/messages/around?row_id=1", hdr)
	// row_id 1 may belong to around-vis; resume happens first so tip won't have that id as a prompt
	// Use the tip's own first timeline row instead, requested via the parent id.
	code, body = get(t, base+"/api/sessions/comp-root/timeline?limit=1", hdr)
	if code != 200 {
		t.Fatalf("resume timeline %d", code)
	}
	tl, _ = pyval.FromJSON(body)
	if v, _ := tl.(*pyval.Map).Get("session_id"); v != "comp-tip" {
		t.Fatalf("resume timeline typography %v", v)
	}
	tipEntries, _ := tl.(*pyval.Map).Get("entries")
	tipRow, _ := tipEntries.([]any)[0].(*pyval.Map).Get("row_id")
	code, body = get(t, base+"/api/sessions/comp-root/messages/around?row_id="+jsonNumber(tipRow), hdr)
	if code != 200 {
		t.Fatalf("resume around %d", code)
	}
	page, _ = pyval.FromJSON(body)
	m = page.(*pyval.Map)
	if v, _ := m.Get("session_id"); v != "comp-tip" {
		t.Fatalf("resume around session typography %v", v)
	}
	pag, _ = m.Get("pagination")
	pm = pag.(*pyval.Map)
	if v, _ := pm.Get("limit"); v != int64(120) {
		t.Fatalf("default limit typography %v", v)
	}
	if v, _ := pm.Get("returned"); v != int64(120) {
		t.Fatalf("default returned typography %v", v)
	}
	if v, _ := pm.Get("has_older"); v != false {
		t.Fatalf("tip has_older typography %v", v)
	}
	if v, _ := pm.Get("has_newer"); v != true {
		t.Fatalf("tip has_newer typography %v", v)
	}
	firstID, _ := m.M["messages"].([]any)[0].(*pyval.Map).Get("id")
	if firstID != tipRow {
		t.Fatalf("around starts at timeline row_id typography %v vs %v", firstID, tipRow)
	}

	code, body = get(t, base+"/api/sessions/foreign/timeline", hdr)
	foreign, _ := pyval.FromJSON(body)
	foreignID, _ := foreign.(*pyval.Map).M["entries"].([]any)[0].(*pyval.Map).Get("row_id")
	code, body = get(t, base+"/api/sessions/around-vis/messages/around?row_id="+jsonNumber(foreignID), hdr)
	if code != http.StatusNotFound {
		t.Fatalf("foreign row %d", code)
	}
	if err := json.Unmarshal(body, &errBody); err != nil {
		t.Fatal(err)
	}
	if errBody["detail"] != store.PromptNotFound {
		t.Fatal("foreign prompt typography")
	}

	// Existing routes must not be stolen by /messages/around.
	code, _ = get(t, base+"/api/sessions/around-vis/messages", hdr)
	if code != 200 {
		t.Fatalf("messages still works %d", code)
	}
	code, _ = get(t, base+"/api/sessions/around-vis/timeline", hdr)
	if code != 200 {
		t.Fatalf("timeline still works %d", code)
	}
	code, _ = get(t, base+"/api/sessions/around-vis", hdr)
	if code != 200 {
		t.Fatalf("detail still works %d", code)
	}
	code, _ = get(t, base+"/api/sessions/search?q=around-vis", hdr)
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
