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

func loadSession(t *testing.T, home, sessionID, cwd string) string {
	t.Helper()
	req := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1}}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"session/load","params":{"sessionId":` + mustJSON(t, sessionID) + `,"cwd":` + mustJSON(t, cwd) + `,"mcpServers":[]}}` + "\n"
	var out bytes.Buffer
	if err := Serve(strings.NewReader(req), &out); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func collectUpdates(t *testing.T, raw string) []map[string]any {
	t.Helper()
	var updates []map[string]any
	for _, line := range strings.Split(strings.TrimSuffix(raw, "\n"), "\n") {
		var frame map[string]any
		if err := json.Unmarshal([]byte(line), &frame); err != nil {
			t.Fatal(err)
		}
		if method, _ := frame["method"].(string); method == "session/update" {
			if _, hasID := frame["id"]; hasID {
				t.Fatalf("notification leaked id: %s", line)
			}
			updates = append(updates, frame["params"].(map[string]any)["update"].(map[string]any))
		}
	}
	return updates
}

func TestSessionLoadRetiresUndrainedQueueRows(t *testing.T) {
	home := p10cHome(t)
	db := openFixture(t, home)
	proj := filepath.Join(home, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	insertSession(t, db, "acp-queue", "acp", "", "Queue", proj, 100, 200, 0)
	if _, err := db.SQL.Exec(`UPDATE sessions SET ended_at = ?, end_reason = ? WHERE id = ?`, 999.0, "tui_close", "acp-queue"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active)
		VALUES (?, 'user', 'asked', 1, 1)`, "acp-queue"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, display_metadata)
		VALUES (?, 'user', 'late', 2, 1, ?)`, "acp-queue", `{"_queued_prompt":1}`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, display_metadata)
		VALUES (?, 'assistant', 'answer', 3, 1, ?)`, "acp-queue", `{"_queued_prompt":1}`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	raw := loadSession(t, home, "acp-queue", proj)
	if !strings.Contains(raw, `"modes"`) {
		t.Fatalf("load failed: %s", raw)
	}
	updates := collectUpdates(t, raw)
	if len(updates) != 2 {
		t.Fatalf("want asked+answer only, got %d %#v", len(updates), updates)
	}
	assertTextUpdate(t, updates[0], "user_message_chunk", "asked", nil)
	assertTextUpdate(t, updates[1], "agent_message_chunk", "answer", nil)

	db2, err := store.OpenReadOnly(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	var ended any
	var reason *string
	if err := db2.SQL.QueryRow(`SELECT ended_at, end_reason FROM sessions WHERE id = ?`, "acp-queue").Scan(&ended, &reason); err != nil {
		t.Fatal(err)
	}
	if ended != nil || reason != nil {
		t.Fatalf("end stamp should be cleared: ended=%v reason=%v", ended, reason)
	}
	var active int
	if err := db2.SQL.QueryRow(`SELECT active FROM messages WHERE session_id = ? AND content = 'late'`, "acp-queue").Scan(&active); err != nil {
		t.Fatal(err)
	}
	if active != 0 {
		t.Fatalf("queued user row still active")
	}
	var assistantActive int
	if err := db2.SQL.QueryRow(`SELECT active FROM messages WHERE session_id = ? AND content = 'answer'`, "acp-queue").Scan(&assistantActive); err != nil {
		t.Fatal(err)
	}
	if assistantActive != 1 {
		t.Fatalf("assistant queued-marker row should stay active")
	}
}

func TestSessionLoadFreezesLegacyResetChild(t *testing.T) {
	home := p10cHome(t)
	db := openFixture(t, home)
	proj := filepath.Join(home, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	key := "agent:main:local:test:lane"
	insertSession(t, db, "reset-parent", "acp", "", "Parent", proj, 100, 200, 1)
	if _, err := db.SQL.Exec(`UPDATE sessions SET session_key = ?, ended_at = ?, end_reason = ? WHERE id = ?`,
		key, 150.0, "session_reset", "reset-parent"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO sessions (id, source, title, cwd, started_at, last_activity_at, message_count, archived, hidden, session_key, parent_session_id)
		VALUES ('reset-child', 'acp', 'Child', ?, 160, 200, 1, 0, 0, ?, 'reset-parent')`, proj, key); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO sessions (id, source, title, cwd, started_at, last_activity_at, message_count, archived, hidden, session_key, parent_session_id, model_config)
		VALUES ('branch-child', 'acp', 'Branch', ?, 170, 200, 1, 0, 0, ?, 'reset-parent', ?)`, proj, key, `{"_branched_from":"reset-parent"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO sessions (id, source, title, cwd, started_at, last_activity_at, message_count, archived, hidden, session_key, parent_session_id)
		VALUES ('tool-child', 'tool', 'Tool', ?, 180, 200, 1, 0, 0, ?, 'reset-parent')`, proj, key); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO sessions (id, source, title, cwd, started_at, last_activity_at, message_count, archived, hidden, session_key, parent_session_id)
		VALUES ('early-child', 'acp', 'Early', ?, 50, 200, 1, 0, 0, ?, 'reset-parent')`, proj, key); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendMessage(store.Message{SessionID: "reset-parent", Role: "user", Content: "hi", Timestamp: 101}); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	raw := loadSession(t, home, "reset-parent", proj)
	if !strings.Contains(raw, `"modes"`) {
		t.Fatalf("load failed: %s", raw)
	}
	db2, err := store.OpenReadOnly(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	assertConfig := func(id, want string, mustContain bool) {
		t.Helper()
		var raw *string
		if err := db2.SQL.QueryRow(`SELECT model_config FROM sessions WHERE id = ?`, id).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		got := ""
		if raw != nil {
			got = *raw
		}
		if mustContain && !strings.Contains(got, want) {
			t.Fatalf("%s model_config %q want %s", id, got, want)
		}
		if !mustContain && strings.Contains(got, want) {
			t.Fatalf("%s model_config unexpectedly contains %s: %q", id, want, got)
		}
	}
	assertConfig("reset-child", `"_reset_from":"reset-parent"`, true)
	assertConfig("branch-child", `"_reset_from"`, false)
	assertConfig("branch-child", `"_branched_from":"reset-parent"`, true)
	assertConfig("tool-child", `"_reset_from"`, false)
	assertConfig("early-child", `"_reset_from"`, false)
}

func TestSessionLoadUnarchivesIdleSweep(t *testing.T) {
	home := p10cHome(t)
	db := openFixture(t, home)
	proj := filepath.Join(home, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	insertSession(t, db, "idle-root", "acp", "", "Root", proj, 100, 200, 1)
	if _, err := db.SQL.Exec(`UPDATE sessions SET ended_at = ?, end_reason = ?, archived = 1, auto_archived = 1 WHERE id = ?`,
		150.0, "compression", "idle-root"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO sessions (id, source, title, cwd, started_at, last_activity_at, message_count, archived, hidden, auto_archived, parent_session_id, ended_at, end_reason)
		VALUES ('idle-tip', 'acp', 'Tip', ?, 160, 200, 1, 1, 0, 1, 'idle-root', 999, 'idle')`, proj); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendMessage(store.Message{SessionID: "idle-tip", Role: "user", Content: "back", Timestamp: 161}); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	raw := loadSession(t, home, "idle-tip", proj)
	if !strings.Contains(raw, `"modes"`) {
		t.Fatalf("load failed: %s", raw)
	}
	db2, err := store.OpenReadOnly(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	for _, id := range []string{"idle-root", "idle-tip"} {
		var archived, auto int
		var ended any
		var reason *string
		if err := db2.SQL.QueryRow(`SELECT archived, auto_archived, ended_at, end_reason FROM sessions WHERE id = ?`, id).
			Scan(&archived, &auto, &ended, &reason); err != nil {
			t.Fatal(err)
		}
		if archived != 0 || auto != 0 {
			t.Fatalf("%s still archived=%d auto=%d", id, archived, auto)
		}
		if id == "idle-tip" && (ended != nil || reason != nil) {
			t.Fatalf("tip end stamp still set")
		}
		if id == "idle-root" && reason != nil && *reason != "compression" {
			t.Fatalf("root end_reason should stay compression, got %v", reason)
		}
	}
}

func TestSessionLoadKeepsManualArchive(t *testing.T) {
	home := p10cHome(t)
	db := openFixture(t, home)
	proj := filepath.Join(home, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	insertSession(t, db, "manual-root", "acp", "", "Root", proj, 100, 200, 1)
	if _, err := db.SQL.Exec(`UPDATE sessions SET ended_at = ?, end_reason = ?, archived = 1, auto_archived = 0 WHERE id = ?`,
		150.0, "compression", "manual-root"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO sessions (id, source, title, cwd, started_at, last_activity_at, message_count, archived, hidden, auto_archived, parent_session_id, ended_at, end_reason)
		VALUES ('manual-tip', 'acp', 'Tip', ?, 160, 200, 1, 1, 0, 1, 'manual-root', 999, 'idle')`, proj); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendMessage(store.Message{SessionID: "manual-tip", Role: "user", Content: "back", Timestamp: 161}); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	raw := loadSession(t, home, "manual-tip", proj)
	if !strings.Contains(raw, `"modes"`) {
		t.Fatalf("load failed: %s", raw)
	}
	db2, err := store.OpenReadOnly(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	var rootArchived, rootAuto, tipArchived, tipAuto int
	if err := db2.SQL.QueryRow(`SELECT archived, auto_archived FROM sessions WHERE id = ?`, "manual-root").Scan(&rootArchived, &rootAuto); err != nil {
		t.Fatal(err)
	}
	if err := db2.SQL.QueryRow(`SELECT archived, auto_archived FROM sessions WHERE id = ?`, "manual-tip").Scan(&tipArchived, &tipAuto); err != nil {
		t.Fatal(err)
	}
	if rootArchived != 1 || rootAuto != 0 {
		t.Fatalf("manual root flags archived=%d auto=%d", rootArchived, rootAuto)
	}
	if tipArchived != 1 || tipAuto != 1 {
		t.Fatalf("tip should stay archived when lineage has a manual archive: archived=%d auto=%d", tipArchived, tipAuto)
	}
}

func TestSessionLoadDisplayDedupesCompactionCopies(t *testing.T) {
	home := p10cHome(t)
	db := openFixture(t, home)
	proj := filepath.Join(home, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	insertSession(t, db, "acp-dedupe", "acp", "", "Dedupe", proj, 100, 200, 0)
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, compacted)
		VALUES (?, 'user', 'hi', 1, 0, 1)`, "acp-dedupe"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, compacted)
		VALUES (?, 'user', 'hi', 1, 1, 0)`, "acp-dedupe"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active)
		VALUES (?, 'assistant', 'hello', 2, 1)`, "acp-dedupe"); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	updates := collectUpdates(t, loadSession(t, home, "acp-dedupe", proj))
	if len(updates) != 2 {
		t.Fatalf("want one hi + hello, got %d %#v", len(updates), updates)
	}
	assertTextUpdate(t, updates[0], "user_message_chunk", "hi", nil)
	assertTextUpdate(t, updates[1], "agent_message_chunk", "hello", nil)
}

func TestSessionLoadSkipsLaterToolCopy(t *testing.T) {
	home := p10cHome(t)
	db := openFixture(t, home)
	proj := filepath.Join(home, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	insertSession(t, db, "acp-toolcopy", "acp", "", "ToolCopy", proj, 100, 200, 0)
	calls := `[{"id":"t1","type":"function","function":{"name":"fixture_tool","arguments":"{}"}}]`
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, tool_calls)
		VALUES (?, 'assistant', '', 3, 1, ?)`, "acp-toolcopy", calls); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, compacted, tool_call_id, tool_name, message_uid, display_order)
		VALUES (?, 'tool', 'original-result', 4, 0, 1, 't1', 'fixture_tool', 'uid-tool-1', 10)`, "acp-toolcopy"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, compacted, tool_call_id, tool_name, message_uid, display_order)
		VALUES (?, 'tool', 'later-copy', 4, 1, 0, 't1', 'fixture_tool', 'uid-tool-1', 20)`, "acp-toolcopy"); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	updates := collectUpdates(t, loadSession(t, home, "acp-toolcopy", proj))
	if len(updates) != 2 {
		t.Fatalf("want start+original complete, got %d %#v", len(updates), updates)
	}
	if updates[0]["sessionUpdate"] != "tool_call" || updates[0]["toolCallId"] != "t1" {
		t.Fatalf("tool start %#v", updates[0])
	}
	if updates[1]["sessionUpdate"] != "tool_call_update" || updates[1]["rawOutput"] != "original-result" {
		t.Fatalf("should keep archived original, got %#v", updates[1])
	}
}

func TestSessionLoadHidesRemovedDisplayGeneration(t *testing.T) {
	home := p10cHome(t)
	db := openFixture(t, home)
	proj := filepath.Join(home, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	insertSession(t, db, "acp-removed", "acp", "", "Removed", proj, 100, 200, 0)
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, compacted)
		VALUES (?, 'user', 'gone', 1, 0, 1)`, "acp-removed"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, compacted)
		VALUES (?, 'user', 'gone', 1, 0, 0)`, "acp-removed"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active)
		VALUES (?, 'user', 'keep', 2, 1)`, "acp-removed"); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	updates := collectUpdates(t, loadSession(t, home, "acp-removed", proj))
	if len(updates) != 1 {
		t.Fatalf("removed generation should be hidden, got %d %#v", len(updates), updates)
	}
	assertTextUpdate(t, updates[0], "user_message_chunk", "keep", nil)
}

func TestSessionLoadReplaysTodoPlan(t *testing.T) {
	home := p10cHome(t)
	db := openFixture(t, home)
	proj := filepath.Join(home, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	insertSession(t, db, "acp-todo", "acp", "", "Todo", proj, 100, 200, 0)
	args := `{"todos":[{"id":"a","content":"ship P10j","status":"in_progress"}]}`
	calls := `[{"id":"td1","type":"function","function":{"name":"todo","arguments":` + mustJSON(t, args) + `}}]`
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, tool_calls)
		VALUES (?, 'assistant', '', 3, 1, ?)`, "acp-todo", calls); err != nil {
		t.Fatal(err)
	}
	result := `{"todos":[{"id":"a","content":"ship P10j","status":"in_progress"},{"id":"b","content":"done item","status":"completed"},{"id":"c","content":"nope","status":"cancelled"}],"summary":{"completed":1,"in_progress":1,"pending":0,"cancelled":1}}`
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, tool_call_id, tool_name)
		VALUES (?, 'tool', ?, 4, 1, 'td1', 'todo')`, "acp-todo", result); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	updates := collectUpdates(t, loadSession(t, home, "acp-todo", proj))
	if len(updates) != 3 {
		t.Fatalf("want start, complete, plan, got %d %#v", len(updates), updates)
	}
	if updates[0]["sessionUpdate"] != "tool_call" || updates[0]["title"] != "todo" || updates[0]["kind"] != "other" {
		t.Fatalf("todo start typography %#v", updates[0])
	}
	if _, ok := updates[0]["rawInput"]; ok {
		t.Fatalf("polished todo must not echo rawInput %#v", updates[0])
	}
	startContent := string(mustMarshal(t, updates[0]["content"]))
	if !strings.Contains(startContent, "Updating todo list") || !strings.Contains(startContent, "- in_progress: ship P10j") {
		t.Fatalf("todo start content %#v", updates[0]["content"])
	}
	if updates[1]["sessionUpdate"] != "tool_call_update" || updates[1]["status"] != "completed" {
		t.Fatalf("todo complete %#v", updates[1])
	}
	if _, ok := updates[1]["rawOutput"]; ok {
		t.Fatalf("polished todo must omit rawOutput %#v", updates[1])
	}
	completeContent := string(mustMarshal(t, updates[1]["content"]))
	if !strings.Contains(completeContent, "**Todo list**") || !strings.Contains(completeContent, "🔄 ship P10j") ||
		!strings.Contains(completeContent, "✅ done item") || !strings.Contains(completeContent, "✗ nope") ||
		!strings.Contains(completeContent, "**Progress:** 1 completed, 1 in progress, 0 pending, 1 cancelled") {
		t.Fatalf("todo complete content %#v", updates[1]["content"])
	}
	if updates[2]["sessionUpdate"] != "plan" {
		t.Fatalf("plan update %#v", updates[2])
	}
	entries, _ := updates[2]["entries"].([]any)
	if len(entries) != 3 {
		t.Fatalf("plan entries %#v", updates[2]["entries"])
	}
	want := []map[string]any{
		{"content": "ship P10j", "priority": "medium", "status": "in_progress"},
		{"content": "done item", "priority": "medium", "status": "completed"},
		{"content": "[cancelled] nope", "priority": "medium", "status": "completed"},
	}
	got, _ := json.Marshal(entries)
	exp, _ := json.Marshal(want)
	if string(got) != string(exp) {
		t.Fatalf("plan entries typography %s want %s", got, exp)
	}
}

func mustMarshal(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
