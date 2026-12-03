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

func TestSessionStatsRequiresToken(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()

	code, body := get(t, base+"/api/sessions/stats", nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("want 401, got %d", code)
	}
	assertUnauthorizedTypography(t, body)
	if store.Exists(store.DefaultPath(os.Getenv("HERMES_HOME"))) {
		t.Fatal("unauthorized GET must not create state.db")
	}

	code, _ = get(t, base+"/api/sessions", nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("list must stay token-gated: %d", code)
	}
	code, _ = get(t, base+"/api/sessions/search", nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("search must stay token-gated: %d", code)
	}
	code, _ = get(t, base+"/api/sessions/missing", nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("detail must stay token-gated: %d", code)
	}
	code, _ = get(t, base+"/api/health", nil)
	if code != 200 {
		t.Fatalf("health broken: %d", code)
	}
	code, _ = get(t, base+"/api/config/defaults", nil)
	if code != 200 {
		t.Fatalf("defaults must stay public: %d", code)
	}
	code, _ = get(t, base+"/api/config", nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("GET /api/config must stay token-gated: %d", code)
	}
}

func TestSessionStatsMissingStoreIs503(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()
	code, body := get(t, base+"/api/sessions/stats", tokenHeader())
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
		t.Fatal("GET /api/sessions/stats created state.db")
	}
}

func TestSessionStatsEmptyStoreTypography(t *testing.T) {
	srv := startLoopback(t)
	home := os.Getenv("HERMES_HOME")
	db, err := store.Open(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	code, body := get(t, "http://"+srv.Addr()+"/api/sessions/stats", tokenHeader())
	if code != 200 {
		t.Fatalf("empty store %d", code)
	}
	assertTypography(t, body, []byte(`{"total":0,"active_store":0,"archived":0,"messages":0,"by_source":{}}`))
}

func TestSessionStatsCountTypography(t *testing.T) {
	srv := startLoopback(t)
	home := os.Getenv("HERMES_HOME")
	db, err := store.Open(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	now := float64(time.Now().Unix())
	// Compression chain: official stats count the root once, not each child (#54298).
	if _, err := db.CreateSession(store.Session{ID: "comp-root", Source: "cli", StartedAt: now - 40}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendMessage(store.Message{SessionID: "comp-root", Role: "user", Content: "root", Timestamp: now - 39}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`UPDATE sessions SET end_reason='compression', ended_at=? WHERE id='comp-root'`, now-38); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateSession(store.Session{ID: "comp-tip", Source: "cli", StartedAt: now - 37, ParentID: "comp-root"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendMessage(store.Message{SessionID: "comp-tip", Role: "user", Content: "tip", Timestamp: now - 36}); err != nil {
		t.Fatal(err)
	}
	// Archived standalone.
	if _, err := db.CreateSession(store.Session{ID: "sess-arch", Source: "cli", Title: "Old", StartedAt: now - 100}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendMessage(store.Message{SessionID: "sess-arch", Role: "user", Content: "old", Timestamp: now - 99}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`UPDATE sessions SET archived=1 WHERE id='sess-arch'`); err != nil {
		t.Fatal(err)
	}
	// Active standalone + a hidden row that official counts still include.
	if _, err := db.CreateSession(store.Session{ID: "sess-live", Source: "cli", Title: "Ship it", StartedAt: now - 10}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendMessage(store.Message{SessionID: "sess-live", Role: "user", Content: "please ship it", Timestamp: now - 9}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateSession(store.Session{ID: "sess-hid", Source: "cron", Title: "Hidden", StartedAt: now - 20}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendMessage(store.Message{SessionID: "sess-hid", Role: "user", Content: "hidden", Timestamp: now - 19}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`UPDATE sessions SET hidden=1 WHERE id='sess-hid'`); err != nil {
		t.Fatal(err)
	}
	// Empty source is official "cli" in by_source.
	if _, err := db.CreateSession(store.Session{ID: "sess-blank", Source: "cli", StartedAt: now - 5}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`UPDATE sessions SET source='' WHERE id='sess-blank'`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	base := "http://" + srv.Addr()
	hdr := tokenHeader()
	code, body := get(t, base+"/api/sessions/stats", hdr)
	if code != 200 {
		t.Fatalf("stats %d", code)
	}
	got, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	page := got.(*pyval.Map)
	if !pyvalEqualKeys(page, []string{"total", "active_store", "archived", "messages", "by_source"}) {
		t.Fatalf("stats key typography %v", page.Keys)
	}
	// 6 physical session rows, 5 listed conversations (compression chain counted once
	// at the root) including hidden and the blank-source row. Official counts do not
	// drop hidden the way the list default filter does.
	if v, _ := page.Get("total"); v != int64(5) {
		t.Fatalf("total typography got %v", v)
	}
	// active_store: exclude archived only (comp-root, sess-live, sess-hid, sess-blank).
	if v, _ := page.Get("active_store"); v != int64(4) {
		t.Fatalf("active_store typography got %v", v)
	}
	if v, _ := page.Get("archived"); v != int64(1) {
		t.Fatalf("archived typography got %v", v)
	}
	// messages counts every physical row, including the compression tip.
	if v, _ := page.Get("messages"); v != int64(5) {
		t.Fatalf("messages typography got %v", v)
	}
	src, _ := page.Get("by_source")
	sm, ok := src.(*pyval.Map)
	if !ok {
		t.Fatal("by_source typography")
	}
	// Official ORDER BY count DESC; empty source is "cli".
	cli, _ := sm.Get("cli")
	cron, _ := sm.Get("cron")
	if cli != int64(4) || cron != int64(1) {
		t.Fatalf("by_source typography cli=%v cron=%v keys=%v", cli, cron, sm.Keys)
	}
	if len(sm.Keys) < 1 || sm.Keys[0] != "cli" {
		t.Fatalf("by_source order typography %v", sm.Keys)
	}

	// Literal /stats must not steal detail/search/list.
	code, _ = get(t, base+"/api/sessions/sess-live", hdr)
	if code != 200 {
		t.Fatalf("detail still works %d", code)
	}
	code, _ = get(t, base+"/api/sessions/search?q=sess-live", hdr)
	if code != 200 {
		t.Fatalf("search still works %d", code)
	}
	code, _ = get(t, base+"/api/sessions", hdr)
	if code != 200 {
		t.Fatalf("list still works %d", code)
	}

	req, err := http.NewRequest(http.MethodPost, base+"/api/sessions/stats", nil)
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

func pyvalEqualKeys(m *pyval.Map, want []string) bool {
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
