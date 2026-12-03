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

func TestSessionSearchRequiresToken(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()

	code, body := get(t, base+"/api/sessions/search", nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("want 401, got %d", code)
	}
	assertUnauthorizedTypography(t, body)
	if store.Exists(store.DefaultPath(os.Getenv("HERMES_HOME"))) {
		t.Fatal("unauthorized GET must not create state.db")
	}

	// Existing routes stay as they were.
	code, _ = get(t, base+"/api/sessions", nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("list must stay token-gated: %d", code)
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

func TestSessionSearchEmptyQueryDoesNotOpenStore(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()
	code, body := get(t, base+"/api/sessions/search?q=", tokenHeader())
	if code != 200 {
		t.Fatalf("empty q: want 200, got %d", code)
	}
	assertTypography(t, body, []byte(`{"results":[]}`))
	if store.Exists(store.DefaultPath(os.Getenv("HERMES_HOME"))) {
		t.Fatal("empty q must not create state.db")
	}
	code, body = get(t, base+"/api/sessions/search?q=%20", tokenHeader())
	if code != 200 {
		t.Fatalf("whitespace q: want 200, got %d", code)
	}
	assertTypography(t, body, []byte(`{"results":[]}`))
}

func TestSessionSearchMissingStoreIs503(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()
	code, body := get(t, base+"/api/sessions/search?q=ship", tokenHeader())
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
		t.Fatal("GET /api/sessions/search created state.db")
	}
}

func TestSessionSearchResultTypography(t *testing.T) {
	srv := startLoopback(t)
	home := os.Getenv("HERMES_HOME")
	db, err := store.Open(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	now := float64(time.Now().Unix())
	if _, err := db.CreateSession(store.Session{
		ID: "sess-live", Source: "cli", Title: "Ship it", Model: "fixture-model", StartedAt: now - 10,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendMessage(store.Message{
		SessionID: "sess-live", Role: "user", Content: "please ship it", Timestamp: now - 9,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateSession(store.Session{
		ID: "sess-cron", Source: "cron", Title: "Nightly", StartedAt: now - 20,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendMessage(store.Message{
		SessionID: "sess-cron", Role: "user", Content: "please ship cron", Timestamp: now - 19,
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	base := "http://" + srv.Addr()
	hdr := tokenHeader()

	// ID match first; unique prefix; official enrichment typography.
	code, body := get(t, base+"/api/sessions/search?q=sess-live", hdr)
	if code != 200 {
		t.Fatalf("id search %d", code)
	}
	got, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	root := got.(*pyval.Map)
	if root.Keys[0] != "results" || len(root.Keys) != 1 {
		t.Fatal("page typography must be {results}")
	}
	results, _ := root.Get("results")
	list, _ := results.([]any)
	if len(list) != 1 {
		t.Fatalf("id search want 1 hit, got %d", len(list))
	}
	row := list[0].(*pyval.Map)
	if v, _ := row.Get("id"); v != "sess-live" {
		t.Fatal("id typography")
	}
	if v, _ := row.Get("session_id"); v != "sess-live" {
		t.Fatal("session_id typography")
	}
	if v, _ := row.Get("lineage_root"); v != "sess-live" {
		t.Fatal("lineage_root typography")
	}
	if v, _ := row.Get("source"); v != "cli" {
		t.Fatal("source typography")
	}
	if v, _ := row.Get("model"); v != "fixture-model" {
		t.Fatal("model typography")
	}
	if v, _ := row.Get("title"); v != "Ship it" {
		t.Fatal("title typography")
	}
	if v, _ := row.Get("snippet"); v != "please ship it" {
		t.Fatal("id-match snippet typography uses the preview")
	}
	if v, _ := row.Get("role"); v != nil {
		t.Fatal("id-match role typography must be null")
	}
	if v, _ := row.Get("profile"); v != "default" {
		t.Fatal("profile typography")
	}
	if v, _ := row.Get("is_default_profile"); v != true {
		t.Fatal("is_default_profile typography")
	}
	if v, _ := row.Get("archived"); v != false {
		t.Fatal("search archived typography is a bool, not a 0/1 int")
	}
	if _, ok := row.Get("is_active"); !ok {
		t.Fatal("summary typography must include is_active")
	}
	// Official key order: hit payload, then lineage stamps, then summary extras.
	for i, k := range []string{"snippet", "role", "source", "model", "session_started", "last_active", "session_id", "lineage_root", "profile", "is_default_profile", "id"} {
		if i >= len(row.Keys) || row.Keys[i] != k {
			t.Fatalf("result key order typography at %d: got %v", i, row.Keys)
		}
	}

	// Unique prefix still hits the ID lane first.
	code, body = get(t, base+"/api/sessions/search?q=sess-li", hdr)
	if code != 200 {
		t.Fatalf("prefix search %d", code)
	}
	got, err = pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	list, _ = got.(*pyval.Map).M["results"].([]any)
	if len(list) != 1 || mustID(list[0]) != "sess-live" {
		t.Fatal("prefix id typography")
	}

	// Content lane: FTS prefix typography with official snippet markers.
	code, body = get(t, base+"/api/sessions/search?q=please", hdr)
	if code != 200 {
		t.Fatalf("content search %d", code)
	}
	got, err = pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	list, _ = got.(*pyval.Map).M["results"].([]any)
	if len(list) < 1 {
		t.Fatal("content search expected hits")
	}
	ids := map[string]bool{}
	for _, item := range list {
		ids[mustID(item)] = true
		m := item.(*pyval.Map)
		if v, _ := m.Get("role"); v != "user" {
			t.Fatal("content-hit role typography")
		}
		snip, _ := m.Get("snippet")
		s, _ := snip.(string)
		if s == "" || !(containsMark(s, ">>>") && containsMark(s, "<<<")) {
			t.Fatal("content-hit snippet typography must use official >>> <<< markers")
		}
	}
	if !ids["sess-live"] || !ids["sess-cron"] {
		t.Fatal("content search should find both sessions")
	}

	// source= filter typography.
	code, body = get(t, base+"/api/sessions/search?q=please&source=cli", hdr)
	if code != 200 {
		t.Fatalf("source filter %d", code)
	}
	got, err = pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	list, _ = got.(*pyval.Map).M["results"].([]any)
	if len(list) != 1 || mustID(list[0]) != "sess-live" {
		t.Fatal("source=cli typography")
	}

	// Title supplement: a term only in the title.
	code, body = get(t, base+"/api/sessions/search?q=Nightly", hdr)
	if code != 200 {
		t.Fatalf("title search %d", code)
	}
	got, err = pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	list, _ = got.(*pyval.Map).M["results"].([]any)
	found := false
	for _, item := range list {
		if mustID(item) == "sess-cron" {
			found = true
		}
	}
	if !found {
		t.Fatal("title-match typography")
	}

	// limit typography: cap, and invalid is 422.
	code, body = get(t, base+"/api/sessions/search?q=please&limit=1", hdr)
	if code != 200 {
		t.Fatalf("limit=1 %d", code)
	}
	got, err = pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	list, _ = got.(*pyval.Map).M["results"].([]any)
	if len(list) != 1 {
		t.Fatalf("limit typography want 1, got %d", len(list))
	}
	code, body = get(t, base+"/api/sessions/search?q=please&limit=foo", hdr)
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("limit=foo typography: want 422, got %d", code)
	}

	// Literal /search must not be treated as a session id (and detail still works).
	code, body = get(t, base+"/api/sessions/sess-live", hdr)
	if code != 200 {
		t.Fatalf("detail still works %d", code)
	}
	code, _ = get(t, base+"/api/sessions", hdr)
	if code != 200 {
		t.Fatalf("list still works %d", code)
	}

	req, err := http.NewRequest(http.MethodPost, base+"/api/sessions/search", nil)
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

func mustID(v any) string {
	m, _ := v.(*pyval.Map)
	if m == nil {
		return ""
	}
	id, _ := m.Get("id")
	s, _ := id.(string)
	return s
}

func containsMark(s, mark string) bool {
	return len(s) >= len(mark) && (s == mark || len(s) > 0 && (func() bool {
		for i := 0; i+len(mark) <= len(s); i++ {
			if s[i:i+len(mark)] == mark {
				return true
			}
		}
		return false
	})())
}
