package server

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func tokenHeader() map[string]string {
	return map[string]string{SessionHeaderName: fixtureToken}
}

func TestSessionsRequiresToken(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()
	code, body := get(t, base+"/api/sessions", nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("want 401, got %d %s", code, body)
	}
	var errBody map[string]any
	if err := json.Unmarshal(body, &errBody); err != nil {
		t.Fatal(err)
	}
	if errBody["detail"] != "Unauthorized" {
		t.Fatalf("401 typography %s", body)
	}
	// Existing public routes stay public.
	code, _ = get(t, base+"/api/health", nil)
	if code != 200 {
		t.Fatalf("health broken: %d", code)
	}
	code, _ = get(t, base+"/api/status", nil)
	if code != 200 {
		t.Fatalf("status broken: %d", code)
	}
}

func TestSessionsMissingStoreIs503(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()
	code, body := get(t, base+"/api/sessions", tokenHeader())
	if code != http.StatusServiceUnavailable {
		t.Fatalf("want 503, got %d %s", code, body)
	}
	var errBody map[string]any
	if err := json.Unmarshal(body, &errBody); err != nil {
		t.Fatal(err)
	}
	if errBody["detail"] != store.SessionStoreUninitialized {
		t.Fatalf("503 typography %s", body)
	}
	// Official browse must not initialize state.db.
	if store.Exists(store.DefaultPath(os.Getenv("HERMES_HOME"))) {
		t.Fatal("GET /api/sessions created state.db")
	}
}

func TestSessionsQueryTypography(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()
	hdr := tokenHeader()
	code, body := get(t, base+"/api/sessions?archived=maybe", hdr)
	if code != http.StatusBadRequest {
		t.Fatalf("archived: want 400, got %d %s", code, body)
	}
	if got := string(body); !containsDetail(got, "archived must be one of: exclude, only, include") {
		t.Fatalf("archived typography %s", body)
	}
	code, body = get(t, base+"/api/sessions?order=foo", hdr)
	if code != http.StatusBadRequest || !containsDetail(string(body), "order must be one of: created, recent") {
		t.Fatalf("order typography %d %s", code, body)
	}
	code, body = get(t, base+"/api/sessions?limit=101", hdr)
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("limit: want 422, got %d %s", code, body)
	}
	var wrap map[string]any
	if err := json.Unmarshal(body, &wrap); err != nil {
		t.Fatal(err)
	}
	details, _ := wrap["detail"].([]any)
	if len(details) == 0 {
		t.Fatalf("limit 422 typography %s", body)
	}
	item, _ := details[0].(map[string]any)
	if item["type"] != "less_than_equal" {
		t.Fatalf("limit type typography %s", body)
	}
	loc, _ := item["loc"].([]any)
	if len(loc) < 2 || loc[0] != "query" || loc[1] != "limit" {
		t.Fatalf("limit loc typography %s", body)
	}
}

func TestSessionsListsOfficialCatalog(t *testing.T) {
	srv := startLoopback(t)
	home := os.Getenv("HERMES_HOME")
	db, err := store.Open(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	now := float64(time.Now().Unix())
	// Visible default row.
	if _, err := db.CreateSession(store.Session{
		ID: "sess-live", Source: "cli", Title: "Ship it", StartedAt: now - 10,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`UPDATE sessions SET message_count=2, last_activity_at=?, cwd=? WHERE id=?`,
		now-5, "/tmp/proj", "sess-live"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active)
		VALUES ('sess-live', 'user', 'please ship it', ?, 1)`, now-9); err != nil {
		t.Fatal(err)
	}
	// Archived is hidden from the default exclude filter.
	if _, err := db.CreateSession(store.Session{
		ID: "sess-arch", Source: "cli", Title: "Old", StartedAt: now - 100,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`UPDATE sessions SET archived=1, message_count=1 WHERE id=?`, "sess-arch"); err != nil {
		t.Fatal(err)
	}
	// Hidden is excluded.
	if _, err := db.CreateSession(store.Session{
		ID: "sess-hid", Source: "cli", Title: "Hidden", StartedAt: now - 20,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`UPDATE sessions SET hidden=1, message_count=1 WHERE id=?`, "sess-hid"); err != nil {
		t.Fatal(err)
	}
	// Child without branch/reset markers is excluded from the catalog.
	if _, err := db.CreateSession(store.Session{
		ID: "sess-child", Source: "cli", Title: "Child", StartedAt: now - 4, ParentID: "sess-live",
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	base := "http://" + srv.Addr()
	hdr := tokenHeader()
	code, body := get(t, base+"/api/sessions", hdr)
	if code != 200 {
		t.Fatalf("list %d %s", code, body)
	}
	var page store.DashboardListPage
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	if page.Limit != 20 || page.Offset != 0 {
		t.Fatalf("page typography %+v", page)
	}
	if page.Total != 1 || len(page.Sessions) != 1 {
		t.Fatalf("want 1 visible session, total=%d n=%d", page.Total, len(page.Sessions))
	}
	if page.Storage == nil || len(page.Storage) != 0 {
		t.Fatalf("storage typography %+v", page.Storage)
	}
	row := page.Sessions[0]
	if row["id"] != "sess-live" || row["title"] != "Ship it" || row["source"] != "cli" {
		t.Fatalf("row typography %#v", row)
	}
	if row["preview"] != "please ship it" {
		t.Fatalf("preview typography %#v", row["preview"])
	}
	if row["archived"] != false || row["pinned"] != false {
		t.Fatalf("bool typography archived=%v pinned=%v", row["archived"], row["pinned"])
	}
	if row["profile"] != "default" || row["is_default_profile"] != true {
		t.Fatalf("profile typography %#v %#v", row["profile"], row["is_default_profile"])
	}
	if _, ok := row["is_active"].(bool); !ok {
		t.Fatalf("is_active typography %#v", row["is_active"])
	}
	if _, ok := row["unread"].(bool); !ok || row["unread"] != false {
		t.Fatalf("unread typography %#v", row["unread"])
	}
	if _, ok := row["model_config"]; ok {
		t.Fatal("compact list must omit model_config")
	}
	if _, ok := row["system_prompt"]; ok {
		t.Fatal("compact list must omit system_prompt")
	}

	code, body = get(t, base+"/api/sessions?archived=only", hdr)
	if code != 200 {
		t.Fatalf("archived=only %d %s", code, body)
	}
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || len(page.Sessions) != 1 || page.Sessions[0]["id"] != "sess-arch" {
		t.Fatalf("archived=only typography total=%d n=%d", page.Total, len(page.Sessions))
	}

	code, body = get(t, base+"/api/sessions?source=cli&min_messages=2", hdr)
	if code != 200 {
		t.Fatalf("filters %d %s", code, body)
	}
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || page.Sessions[0]["id"] != "sess-live" {
		t.Fatalf("source/min_messages typography total=%d", page.Total)
	}

	code, body = get(t, base+"/api/sessions?limit=0", hdr)
	if code != 200 {
		t.Fatalf("limit=0 %d %s", code, body)
	}
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	if page.Limit != 0 || len(page.Sessions) != 0 || page.Total != 1 {
		t.Fatalf("limit=0 typography limit=%d n=%d total=%d", page.Limit, len(page.Sessions), page.Total)
	}

	// POST must not run (no model path).
	req, err := http.NewRequest(http.MethodPost, base+"/api/sessions", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(SessionHeaderName, fixtureToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST typography %d", resp.StatusCode)
	}
}

func containsDetail(body, want string) bool {
	return strings.Contains(body, want)
}
