package acp

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func p10cHome(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HERMES_HOME", dir)
	t.Setenv("HOME", filepath.Join(dir, "uh"))
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("OPENROUTER_API_KEY", "")
	if err := os.MkdirAll(filepath.Join(dir, "uh"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func openFixture(t *testing.T, home string) *store.DB {
	t.Helper()
	db, err := store.Open(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func insertSession(t *testing.T, db *store.DB, id, source, created, title, cwd string, started, last float64, messages int) {
	t.Helper()
	_, err := db.SQL.Exec(`INSERT INTO sessions (id, source, created_source, title, cwd, started_at, last_activity_at, message_count, archived, hidden)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0, 0)`, id, source, created, title, cwd, started, last, messages)
	if err != nil {
		t.Fatal(err)
	}
}

func rpcList(t *testing.T, params string) (ListSessionsResult, string) {
	t.Helper()
	if params == "" {
		params = "{}"
	}
	req := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1}}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"session/list","params":` + params + `}` + "\n"
	var out bytes.Buffer
	if err := Serve(strings.NewReader(req), &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("want 2 lines, got %q", out.String())
	}
	var resp struct {
		Result ListSessionsResult `json:"result"`
		Error  *rpcError          `json:"error"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Error != nil {
		t.Fatalf("error %+v", resp.Error)
	}
	return resp.Result, lines[1]
}

func TestFormatUpdatedAtISO(t *testing.T) {
	if got := formatUnixISO(123.0); got != "1970-01-01T00:02:03+00:00" {
		t.Fatalf("123.0 -> %q", got)
	}
	if got := formatUnixISO(1700000000.0); got != "2023-11-14T22:13:20+00:00" {
		t.Fatalf("1700000000 -> %q", got)
	}
	if got := formatUnixISO(1700000000.5); got != "2023-11-14T22:13:20.500000+00:00" {
		t.Fatalf("1700000000.5 -> %q", got)
	}
}

func TestListSessionsEmptyWithoutStore(t *testing.T) {
	p10cHome(t)
	got, raw := rpcList(t, "")
	if len(got.Sessions) != 0 || got.NextCursor != "" {
		t.Fatalf("%+v raw=%s", got, raw)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatal(err)
	}
	result := m["result"].(map[string]any)
	if _, ok := result["nextCursor"]; ok {
		t.Fatalf("nextCursor should be unset on an empty page: %s", raw)
	}
	if result["sessions"] == nil {
		t.Fatalf("sessions must be [] not null: %s", raw)
	}
}

func TestListSessionsCatalogAndFilters(t *testing.T) {
	home := p10cHome(t)
	db := openFixture(t, home)
	proj := filepath.Join(home, "proj")
	other := filepath.Join(home, "other")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	insertSession(t, db, "acp-new", "acp", "", "Fix Zed session history", proj, 100, 300, 2)
	insertSession(t, db, "acp-old", "local", "acp", "", other, 50, 200, 1)
	insertSession(t, db, "cli-row", "cli", "", "CLI only", proj, 90, 400, 3)
	insertSession(t, db, "acp-empty", "acp", "", "Empty", proj, 80, 500, 0)

	got, _ := rpcList(t, "{}")
	if len(got.Sessions) != 2 {
		t.Fatalf("want 2 ACP rows, got %+v", got.Sessions)
	}
	if got.Sessions[0].SessionID != "acp-new" || got.Sessions[1].SessionID != "acp-old" {
		t.Fatalf("order %+v", got.Sessions)
	}
	if got.Sessions[0].Title != "Fix Zed session history" {
		t.Fatalf("title %q", got.Sessions[0].Title)
	}
	if got.Sessions[0].CWD != proj {
		t.Fatalf("cwd %q", got.Sessions[0].CWD)
	}
	if got.Sessions[0].UpdatedAt == nil || *got.Sessions[0].UpdatedAt != formatUnixISO(300) {
		t.Fatalf("updatedAt %v want %s", got.Sessions[0].UpdatedAt, formatUnixISO(300))
	}
	// local+created_source=acp with no title uses cwd leaf.
	if got.Sessions[1].Title != "other" {
		t.Fatalf("fallback title %q", got.Sessions[1].Title)
	}

	filtered, _ := rpcList(t, `{"cwd":`+mustJSON(t, proj)+`}`)
	if len(filtered.Sessions) != 1 || filtered.Sessions[0].SessionID != "acp-new" {
		t.Fatalf("cwd filter %+v", filtered.Sessions)
	}
}

func TestListSessionsCursorPagination(t *testing.T) {
	home := p10cHome(t)
	db := openFixture(t, home)
	// 51 ACP sessions, newest last_activity first in the listing.
	for i := 0; i < 51; i++ {
		id := "s-" + pad2(i)
		insertSession(t, db, id, "acp", "", id, "/tmp/p10c", 1, float64(1000-i), 1)
	}
	page, _ := rpcList(t, "{}")
	if len(page.Sessions) != 50 || page.NextCursor != "s-49" {
		t.Fatalf("page1 len=%d cursor=%q first=%q last=%q", len(page.Sessions), page.NextCursor, page.Sessions[0].SessionID, page.Sessions[len(page.Sessions)-1].SessionID)
	}
	if page.Sessions[0].SessionID != "s-00" {
		t.Fatalf("newest %q", page.Sessions[0].SessionID)
	}
	page2, raw := rpcList(t, `{"cursor":"s-49"}`)
	if len(page2.Sessions) != 1 || page2.Sessions[0].SessionID != "s-50" || page2.NextCursor != "" {
		t.Fatalf("page2 %+v raw=%s", page2, raw)
	}
	unknown, _ := rpcList(t, `{"cursor":"does-not-exist"}`)
	if len(unknown.Sessions) != 0 || unknown.NextCursor != "" {
		t.Fatalf("unknown cursor must be empty, got %+v", unknown)
	}
}

func TestSessionPromptStaysMethodNotFound(t *testing.T) {
	p10cHome(t)
	req := `{"jsonrpc":"2.0","id":1,"method":"session/prompt","params":{"sessionId":"x","prompt":[]}}` + "\n"
	var out bytes.Buffer
	if err := Serve(strings.NewReader(req), &out); err != nil {
		t.Fatal(err)
	}
	var resp map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(out.String())), &resp); err != nil {
		t.Fatal(err)
	}
	errObj := resp["error"].(map[string]any)
	if errObj["code"].(float64) != -32601 || errObj["message"] != "Method not found" {
		t.Fatalf("error %v", errObj)
	}
	if errObj["data"].(map[string]any)["method"] != "session/prompt" {
		t.Fatalf("data %v", errObj["data"])
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func pad2(i int) string {
	if i < 10 {
		return "0" + string(rune('0'+i))
	}
	return string(rune('0'+i/10)) + string(rune('0'+i%10))
}
