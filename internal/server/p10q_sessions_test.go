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

func TestSessionDetailRequiresToken(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()

	code, body := get(t, base+"/api/sessions/sess-live", nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("want 401, got %d", code)
	}
	assertUnauthorizedTypography(t, body)

	// 401 is decided before the missing-store 503.
	if store.Exists(store.DefaultPath(os.Getenv("HERMES_HOME"))) {
		t.Fatal("unauthorized GET must not create state.db")
	}

	code, _ = get(t, base+"/api/sessions", nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("list must stay token-gated: %d", code)
	}
	code, _ = get(t, base+"/api/health", nil)
	if code != 200 {
		t.Fatalf("health broken: %d", code)
	}
	code, _ = get(t, base+"/api/status", nil)
	if code != 200 {
		t.Fatalf("status broken: %d", code)
	}
	code, _ = get(t, base+"/api/config/defaults", nil)
	if code != 200 {
		t.Fatalf("defaults must stay public: %d", code)
	}
	code, _ = get(t, base+"/api/config/schema", nil)
	if code != 200 {
		t.Fatalf("schema must stay public: %d", code)
	}
	code, _ = get(t, base+"/api/config", nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("GET /api/config must stay token-gated: %d", code)
	}
	code, _ = get(t, base+"/api/host/identity", nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("identity must stay token-gated: %d", code)
	}
}

func TestSessionDetailMissingStoreIs503(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()
	code, body := get(t, base+"/api/sessions/sess-live", tokenHeader())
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
		t.Fatal("GET /api/sessions/{id} created state.db")
	}
}

func TestSessionDetailNotFoundTypography(t *testing.T) {
	srv := startLoopback(t)
	home := os.Getenv("HERMES_HOME")
	db, err := store.Open(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateSession(store.Session{ID: "sess-live", Source: "cli", Title: "Ship it", StartedAt: 100}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateSession(store.Session{ID: "sess-late", Source: "cli", Title: "Later", StartedAt: 101}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	base := "http://" + srv.Addr()
	hdr := tokenHeader()
	code, body := get(t, base+"/api/sessions/missing", hdr)
	if code != http.StatusNotFound {
		t.Fatalf("missing: want 404, got %d", code)
	}
	var errBody map[string]any
	if err := json.Unmarshal(body, &errBody); err != nil {
		t.Fatal(err)
	}
	if errBody["detail"] != store.SessionNotFound {
		t.Fatal("404 typography")
	}

	// Ambiguous prefix is official None → 404, not 300.
	code, body = get(t, base+"/api/sessions/sess-l", hdr)
	if code != http.StatusNotFound {
		t.Fatalf("ambiguous prefix: want 404, got %d", code)
	}
	if err := json.Unmarshal(body, &errBody); err != nil {
		t.Fatal(err)
	}
	if errBody["detail"] != store.SessionNotFound {
		t.Fatal("ambiguous prefix typography")
	}
}

func TestSessionDetailRowTypography(t *testing.T) {
	srv := startLoopback(t)
	home := os.Getenv("HERMES_HOME")
	db, err := store.Open(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	now := float64(time.Now().Unix())
	if _, err := db.CreateSession(store.Session{
		ID: "sess-live", Source: "cli", Title: "Ship it", StartedAt: now - 10,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`UPDATE sessions SET
		message_count=2, cwd=?, model=?, model_config=?, archived=0, pinned=1, hidden=0
		WHERE id=?`,
		"/tmp/proj", "fixture-model", `{"_reset_from":"sess-root"}`, "sess-live"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateSession(store.Session{
		ID: "sess-arch", Source: "cli", Title: "Old", StartedAt: now - 100,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`UPDATE sessions SET archived=1, message_count=1 WHERE id=?`, "sess-arch"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	base := "http://" + srv.Addr()
	hdr := tokenHeader()
	code, body := get(t, base+"/api/sessions/sess-live", hdr)
	if code != 200 {
		t.Fatalf("detail %d", code)
	}
	got, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	row, ok := got.(*pyval.Map)
	if !ok {
		t.Fatalf("root %T", got)
	}
	// Official as_session_row key order, then markers, then profile stamps.
	if len(row.Keys) < 68 {
		t.Fatalf("detail field count typography %d", len(row.Keys))
	}
	if row.Keys[0] != "id" || row.Keys[1] != "runtime_revision" {
		t.Fatal("SESSION_ROW_COLUMNS typography: id then runtime_revision")
	}
	if idx := indexOf(row.Keys, "system_prompt"); idx < 0 {
		t.Fatal("detail must include system_prompt (not compact list typography)")
	}
	if idx := indexOf(row.Keys, "model_config"); idx < 0 {
		t.Fatal("detail must include model_config")
	}
	if row.Keys[len(row.Keys)-2] != "profile" || row.Keys[len(row.Keys)-1] != "is_default_profile" {
		t.Fatal("profile stamps typography must be last")
	}
	if idx := indexOf(row.Keys, "_reset_from"); idx < 0 || idx > len(row.Keys)-3 {
		t.Fatal("_reset_from typography must sit after the stored columns and before profile")
	}
	if v, _ := row.Get("id"); v != "sess-live" {
		t.Fatal("id typography")
	}
	if v, _ := row.Get("source"); v != "cli" {
		t.Fatal("source typography")
	}
	if v, _ := row.Get("title"); v != "Ship it" {
		t.Fatal("title typography")
	}
	if v, _ := row.Get("model"); v != "fixture-model" {
		t.Fatal("model typography")
	}
	if v, _ := row.Get("cwd"); v != "/tmp/proj" {
		t.Fatal("cwd typography")
	}
	if v, _ := row.Get("_reset_from"); v != "sess-root" {
		t.Fatal("marker typography")
	}
	if v, _ := row.Get("profile"); v != "default" {
		t.Fatal("profile typography")
	}
	if v, _ := row.Get("is_default_profile"); v != true {
		t.Fatal("is_default_profile typography")
	}
	// List converts archived/pinned to JSON booleans; detail keeps official 0/1 ints.
	if v, _ := row.Get("archived"); v != int64(0) {
		t.Fatalf("archived typography want int 0, got %v (%T)", v, v)
	}
	if v, _ := row.Get("pinned"); v != int64(1) {
		t.Fatalf("pinned typography want int 1, got %v (%T)", v, v)
	}
	if v, _ := row.Get("hidden"); v != int64(0) {
		t.Fatalf("hidden typography want int 0, got %v (%T)", v, v)
	}
	if v, _ := row.Get("expiry_finalized"); v != int64(0) {
		t.Fatalf("expiry_finalized typography want int 0, got %v (%T)", v, v)
	}
	if _, ok := row.Get("is_active"); ok {
		t.Fatal("detail must not invent list-only is_active")
	}
	if _, ok := row.Get("preview"); ok {
		t.Fatal("detail must not invent list-only preview")
	}
	if _, ok := row.Get("unread"); ok {
		t.Fatal("detail must not invent list-only unread")
	}
	mc, _ := row.Get("model_config")
	if _, isMap := mc.(*pyval.Map); isMap {
		t.Fatal("model_config typography must stay stored text, not a parsed object")
	}
	if s, _ := mc.(string); s != `{"_reset_from":"sess-root"}` {
		t.Fatal("model_config stored-text typography")
	}

	// Unique prefix resolve.
	code, body = get(t, base+"/api/sessions/sess-li", hdr)
	if code != 200 {
		t.Fatalf("unique prefix %d", code)
	}
	got, err = pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := got.(*pyval.Map).Get("id"); v != "sess-live" {
		t.Fatal("unique prefix typography")
	}

	// List typography stays boolean archived/pinned and must still see this row.
	code, body = get(t, base+"/api/sessions", hdr)
	if code != 200 {
		t.Fatalf("list %d", code)
	}
	var page store.DashboardListPage
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	if page.Total < 1 || page.Sessions[0]["id"] != "sess-live" {
		t.Fatal("list typography broken by detail")
	}
	if page.Sessions[0]["pinned"] != true {
		t.Fatal("list pinned typography must stay bool")
	}

	// A malformed patch is rejected, and an unfenced delete never commits.
	for _, method := range []string{http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodPost} {
		req, err := http.NewRequest(method, base+"/api/sessions/sess-live", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set(SessionHeaderName, fixtureToken)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		expected := http.StatusMethodNotAllowed
		switch method {
		case http.MethodPatch:
			expected = http.StatusUnprocessableEntity
		case http.MethodDelete:
			expected = http.StatusConflict
		}
		if resp.StatusCode != expected {
			t.Fatalf("%s typography %d", method, resp.StatusCode)
		}
	}
}
