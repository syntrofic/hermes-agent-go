package acp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSessionLoadRedactsBrowserPreviewTypography(t *testing.T) {
	home := p10cHome(t)
	db := openFixture(t, home)
	proj := filepath.Join(home, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	insertSession(t, db, "acp-redact", "acp", "", "Redact", proj, 100, 200, 0)
	token := "xoxb-TESTONLY-token-aaaa"
	typeArgs := `{"ref":"@e3","text":"` + token + `"}`
	typeCalls := `[{"id":"bt1","type":"function","function":{"name":"browser_type","arguments":` + mustJSON(t, typeArgs) + `}}]`
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, tool_calls)
		VALUES (?, 'assistant', '', 1, 1, ?)`, "acp-redact", typeCalls); err != nil {
		t.Fatal(err)
	}
	execCode := "fill_input('#p', 'TESTONLY-Correct!')"
	execArgs := `{"code":` + mustJSON(t, execCode) + `}`
	execCalls := `[{"id":"be1","type":"function","function":{"name":"browser_exec","arguments":` + mustJSON(t, execArgs) + `}}]`
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, tool_calls)
		VALUES (?, 'assistant', '', 2, 1, ?)`, "acp-redact", execCalls); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	updates := collectUpdates(t, loadSession(t, home, "acp-redact", proj))
	if len(updates) < 2 {
		t.Fatalf("want tool starts, got %d", len(updates))
	}
	title, _ := updates[0]["title"].(string)
	if title != "browser_type: xoxb-T...aaaa" {
		t.Fatal("browser_type title typography")
	}
	if _, ok := updates[0]["rawInput"]; ok {
		t.Fatal("polished browser_type must not echo rawInput")
	}
	if strings.Contains(title, token) {
		t.Fatal("browser_type title leaked fixture typography")
	}

	execTitle, _ := updates[1]["title"].(string)
	if !strings.HasPrefix(execTitle, "browser_exec: ") || !strings.Contains(execTitle, "***") {
		t.Fatal("browser_exec title typography")
	}
	if strings.Contains(execTitle, "TESTONLY-Correct!") {
		t.Fatal("browser_exec title leaked fixture typography")
	}
}
