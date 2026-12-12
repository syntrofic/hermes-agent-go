package acp

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/gitprobe"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func TestSessionLoadPersistsCWDAndLocalGit(t *testing.T) {
	home := p10cHome(t)
	db := openFixture(t, home)
	repo := filepath.Join(home, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	initLocalGit(t, repo)
	old := filepath.Join(home, "old")
	if err := os.MkdirAll(old, 0o755); err != nil {
		t.Fatal(err)
	}
	insertSession(t, db, "acp-cwd", "acp", "", "CWD", old, 100, 200, 0)
	if _, err := db.AppendMessage(store.Message{SessionID: "acp-cwd", Role: "user", Content: "hello", Timestamp: 101}); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	req := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1}}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"session/load","params":{"sessionId":"acp-cwd","cwd":` + mustJSON(t, repo) + `,"mcpServers":[]}}` + "\n"
	var out bytes.Buffer
	if err := Serve(strings.NewReader(req), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"modes"`) {
		t.Fatalf("load failed: %s", out.String())
	}

	db2, err := store.OpenReadOnly(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	var cwd, branch, root, mc string
	var gen int
	if err := db2.SQL.QueryRow(`SELECT cwd, COALESCE(git_branch,''), COALESCE(git_repo_root,''), COALESCE(git_metadata_generation,0), COALESCE(model_config,'') FROM sessions WHERE id = ?`, "acp-cwd").
		Scan(&cwd, &branch, &root, &gen, &mc); err != nil {
		t.Fatal(err)
	}
	if cwd != repo {
		t.Fatalf("cwd persisted %q want %q", cwd, repo)
	}
	if gen < 1 {
		t.Fatalf("generation %d", gen)
	}
	if branch == "" || root == "" {
		t.Fatalf("local git meta missing branch=%q root=%q", branch, root)
	}
	if !strings.Contains(root, "repo") {
		t.Fatalf("repo root typography %q", root)
	}
	if !strings.Contains(mc, repo) {
		t.Fatalf("model_config.cwd missing: %s", mc)
	}
}

func TestSessionLoadReopensEndedRow(t *testing.T) {
	home := p10cHome(t)
	db := openFixture(t, home)
	proj := filepath.Join(home, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	insertSession(t, db, "acp-ended", "acp", "", "Ended", proj, 100, 200, 0)
	if _, err := db.SQL.Exec(`UPDATE sessions SET ended_at = ?, end_reason = ? WHERE id = ?`, 999.0, "acp_disconnect", "acp-ended"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendMessage(store.Message{SessionID: "acp-ended", Role: "user", Content: "still here", Timestamp: 101}); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	req := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1}}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"session/load","params":{"sessionId":"acp-ended","cwd":` + mustJSON(t, proj) + `,"mcpServers":[]}}` + "\n"
	var out bytes.Buffer
	if err := Serve(strings.NewReader(req), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"modes"`) {
		t.Fatalf("ended load should succeed: %s", out.String())
	}
	db2, err := store.OpenReadOnly(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	var ended any
	var reason *string
	if err := db2.SQL.QueryRow(`SELECT ended_at, end_reason FROM sessions WHERE id = ?`, "acp-ended").Scan(&ended, &reason); err != nil {
		t.Fatal(err)
	}
	if ended != nil {
		t.Fatalf("ended_at still set: %v", ended)
	}
	if reason != nil {
		t.Fatalf("end_reason still set: %v", *reason)
	}
}

func TestSessionLoadReplaysThoughtToolRefusedCompaction(t *testing.T) {
	home := p10cHome(t)
	db := openFixture(t, home)
	proj := filepath.Join(home, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	insertSession(t, db, "acp-replay", "acp", "", "Replay", proj, 100, 200, 0)
	if _, err := db.AppendMessage(store.Message{SessionID: "acp-replay", Role: "user", Content: "hi", Timestamp: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, reasoning_content)
		VALUES (?, 'assistant', 'hello', 2, 1, ?)`, "acp-replay", "thinking aloud"); err != nil {
		t.Fatal(err)
	}
	calls := `[{"id":"t1","type":"function","function":{"name":"fixture_tool","arguments":"{}"}}]`
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, tool_calls)
		VALUES (?, 'assistant', '', 3, 1, ?)`, "acp-replay", calls); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, tool_call_id, tool_name)
		VALUES (?, 'tool', 'ok-result', 4, 1, 't1', 'fixture_tool')`, "acp-replay"); err != nil {
		t.Fatal(err)
	}
	meta := `{"content_refused":{"notice":"This message was refused by the model's safety filter — try a different query."}}`
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, compacted, display_kind, display_metadata)
		VALUES (?, 'user', 'do something bad', 5, 0, 1, 'content_refused', ?)`, "acp-replay", meta); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO messages (session_id, role, content, timestamp, active, compacted, _compressed_summary)
		VALUES (?, 'assistant', '[CONTEXT COMPACTION — REFERENCE ONLY] Earlier turns were compacted into the summary below.', 6, 0, 1, 1)`, "acp-replay"); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	req := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1}}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"session/load","params":{"sessionId":"acp-replay","cwd":` + mustJSON(t, proj) + `,"mcpServers":[]}}` + "\n"
	var out bytes.Buffer
	if err := Serve(strings.NewReader(req), &out); err != nil {
		t.Fatal(err)
	}
	var updates []map[string]any
	for _, line := range strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n") {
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
	if len(updates) != 8 {
		t.Fatalf("want 8 replay updates, got %d %#v", len(updates), updates)
	}
	assertTextUpdate(t, updates[0], "user_message_chunk", "hi", nil)
	assertTextUpdate(t, updates[1], "agent_thought_chunk", "thinking aloud", nil)
	assertTextUpdate(t, updates[2], "agent_message_chunk", "hello", nil)
	if updates[3]["sessionUpdate"] != "tool_call" || updates[3]["toolCallId"] != "t1" {
		t.Fatalf("tool start %#v", updates[3])
	}
	if updates[3]["title"] != "fixture_tool" || updates[3]["kind"] != "other" {
		t.Fatalf("tool start typography %#v", updates[3])
	}
	if updates[4]["sessionUpdate"] != "tool_call_update" || updates[4]["toolCallId"] != "t1" || updates[4]["status"] != "completed" {
		t.Fatalf("tool complete %#v", updates[4])
	}
	if updates[4]["rawOutput"] != "ok-result" {
		t.Fatalf("rawOutput typography %#v", updates[4])
	}
	assertTextUpdate(t, updates[5], "user_message_chunk", "do something bad", map[string]any{"hermes": map[string]any{"contentRefused": true}})
	assertTextUpdate(t, updates[6], "agent_message_chunk", contentRefusedNotice, nil)
	assertTextUpdate(t, updates[7], "agent_message_chunk", "[CONTEXT COMPACTION — REFERENCE ONLY] Earlier turns were compacted into the summary below.", map[string]any{"hermes": map[string]any{"compactionSummary": true}})
	gotMeta := updates[7]["_meta"].(map[string]any)["hermes"].(map[string]any)
	if gotMeta["compactionSummary"] != true {
		t.Fatalf("compaction _meta %#v", updates[7]["_meta"])
	}
}

func assertTextUpdate(t *testing.T, update map[string]any, tag, text string, meta map[string]any) {
	t.Helper()
	if update["sessionUpdate"] != tag {
		t.Fatalf("tag %v want %s in %#v", update["sessionUpdate"], tag, update)
	}
	content := update["content"].(map[string]any)
	if content["type"] != "text" || content["text"] != text {
		t.Fatalf("content %#v want %q", content, text)
	}
	if meta == nil {
		if _, ok := update["_meta"]; ok {
			t.Fatalf("unexpected _meta %#v", update["_meta"])
		}
		return
	}
	got, _ := update["_meta"].(map[string]any)
	if got["hermes"].(map[string]any)["contentRefused"] != true && got["hermes"].(map[string]any)["compactionSummary"] != true {
		if !jsonishEqual(meta, got) {
			t.Fatalf("_meta %#v want %#v", got, meta)
		}
	}
}

func jsonishEqual(a, b any) bool {
	ab, _ := json.Marshal(a)
	bb, _ := json.Marshal(b)
	var ax, bx any
	_ = json.Unmarshal(ab, &ax)
	_ = json.Unmarshal(bb, &bx)
	return string(ab) == string(bb) // loose; tests use specific keys
}

func initLocalGit(t *testing.T, dir string) {
	t.Helper()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(gitprobe.IsolatedEnv(),
			"GIT_AUTHOR_NAME=P10i Fixture",
			"GIT_AUTHOR_EMAIL=p10i@test.invalid",
			"GIT_COMMITTER_NAME=P10i Fixture",
			"GIT_COMMITTER_EMAIL=p10i@test.invalid",
		)
		cmd.Stdin = nil
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init")
	if err := os.WriteFile(filepath.Join(dir, "README"), []byte("fixture"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "README")
	run("-c", "commit.gpgsign=false", "commit", "-m", "fixture")
}
