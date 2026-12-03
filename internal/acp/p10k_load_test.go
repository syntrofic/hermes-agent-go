package acp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

)

func TestSessionLoadReplaysPolishedToolTypography(t *testing.T) {
	home := p10cHome(t)
	db := openFixture(t, home)
	proj := filepath.Join(home, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	insertSession(t, db, "acp-polish", "acp", "", "Polish", proj, 100, 200, 0)
	termArgs := `{"command":"ls -la"}`
	termCalls := `[{"id":"term1","type":"function","function":{"name":"terminal","arguments":` + mustJSON(t, termArgs) + `}}]`
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, tool_calls)
		VALUES (?, 'assistant', '', 1, 1, ?)`, "acp-polish", termCalls); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, tool_call_id, tool_name)
		VALUES (?, 'tool', 'ok-out', 2, 1, 'term1', 'terminal')`, "acp-polish"); err != nil {
		t.Fatal(err)
	}
	readArgs := `{"path":"/tmp/foo/bar.go","offset":10,"limit":20}`
	readCalls := `[{"id":"rf1","type":"function","function":{"name":"read_file","arguments":` + mustJSON(t, readArgs) + `}}]`
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, tool_calls)
		VALUES (?, 'assistant', '', 3, 1, ?)`, "acp-polish", readCalls); err != nil {
		t.Fatal(err)
	}
	readResult := `{"content":"| 10| hello\n| 11| world","path":"/tmp/foo/bar.go","total_lines":100}`
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, tool_call_id, tool_name)
		VALUES (?, 'tool', ?, 4, 1, 'rf1', 'read_file')`, "acp-polish", readResult); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	updates := collectUpdates(t, loadSession(t, home, "acp-polish", proj))
	if len(updates) != 4 {
		t.Fatalf("want 4 updates, got %d %#v", len(updates), updates)
	}
	if updates[0]["sessionUpdate"] != "tool_call" || updates[0]["title"] != "terminal: ls -la" || updates[0]["kind"] != "execute" {
		t.Fatalf("terminal start typography %#v", updates[0])
	}
	if _, ok := updates[0]["rawInput"]; ok {
		t.Fatalf("polished terminal must not echo rawInput")
	}
	start := string(mustMarshal(t, updates[0]["content"]))
	if !strings.Contains(start, "$ ls -la") {
		t.Fatalf("terminal start content %#v", updates[0]["content"])
	}
	locs, _ := updates[0]["locations"].([]any)
	if locs == nil {
		t.Fatalf("official start always includes locations, even empty: %#v", updates[0])
	}
	if len(locs) != 0 {
		t.Fatalf("terminal locations want [], got %#v", locs)
	}
	if updates[1]["sessionUpdate"] != "tool_call_update" || updates[1]["status"] != "completed" {
		t.Fatalf("terminal complete %#v", updates[1])
	}
	if _, ok := updates[1]["rawOutput"]; ok {
		t.Fatalf("polished terminal must omit rawOutput")
	}
	if !strings.Contains(string(mustMarshal(t, updates[1]["content"])), "ok-out") {
		t.Fatalf("terminal complete content %#v", updates[1]["content"])
	}
	if updates[2]["title"] != "read_file: bar.go L10-29" || updates[2]["kind"] != "read" {
		t.Fatalf("read_file start typography %#v", updates[2])
	}
	if _, ok := updates[2]["content"]; ok {
		t.Fatalf("read_file start must not invent content %#v", updates[2]["content"])
	}
	rawLocs, _ := json.Marshal(updates[2]["locations"])
	var gotLocs []map[string]any
	if err := json.Unmarshal(rawLocs, &gotLocs); err != nil {
		t.Fatal(err)
	}
	if len(gotLocs) != 1 || gotLocs[0]["path"] != "/tmp/foo/bar.go" || gotLocs[0]["line"] != float64(10) {
		t.Fatalf("read_file locations %#v", updates[2]["locations"])
	}
	complete := string(mustMarshal(t, updates[3]["content"]))
	if !strings.Contains(complete, "Read /tmp/foo/bar.go (from line 10, limit 20) — 100 total lines") ||
		!strings.Contains(complete, "| 10| hello") {
		t.Fatalf("read_file complete typography %#v", updates[3]["content"])
	}
}
