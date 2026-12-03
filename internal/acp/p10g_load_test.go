package acp

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func TestSessionLoadNotFoundIsEmptySuccess(t *testing.T) {
	home := p10cHome(t)
	req := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1}}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"session/load","params":{"sessionId":"bogus","cwd":".","mcpServers":[]}}` + "\n"
	var out bytes.Buffer
	if err := Serve(strings.NewReader(req), &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("want 2 lines, got %q", out.String())
	}
	var resp map[string]any
	if err := json.Unmarshal([]byte(lines[1]), &resp); err != nil {
		t.Fatal(err)
	}
	if _, ok := resp["error"]; ok {
		t.Fatalf("official missing load is empty success, not an error: %s", lines[1])
	}
	result, ok := resp["result"].(map[string]any)
	if !ok || len(result) != 0 {
		t.Fatalf("want result={}: %s", lines[1])
	}
	if store.Exists(store.DefaultPath(home)) {
		t.Fatal("session/load must not create state.db when the session is missing")
	}
}

func TestSessionLoadRestoresCatalogAndReplaysHistory(t *testing.T) {
	home := p10cHome(t)
	db := openFixture(t, home)
	proj := filepath.Join(home, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	insertSession(t, db, "acp-with-history", "acp", "", "Existing thread", proj, 100, 200, 0)
	if _, err := db.AppendMessage(store.Message{SessionID: "acp-with-history", Role: "user", Content: "hello from fixture", Timestamp: 101}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AppendMessage(store.Message{SessionID: "acp-with-history", Role: "assistant", Content: "hi back", Timestamp: 102}); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	req := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1}}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"session/load","params":{"sessionId":"acp-with-history","cwd":` + mustJSON(t, proj) + `,"mcpServers":[]}}` + "\n" +
		`{"jsonrpc":"2.0","id":3,"method":"session/list","params":{}}` + "\n"
	var out bytes.Buffer
	if err := Serve(strings.NewReader(req), &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) < 4 {
		t.Fatalf("want initialize + 2 updates + load + list, got %q", out.String())
	}

	updates := []map[string]any{}
	var loadRaw, listRaw string
	for _, line := range lines[1:] {
		var frame map[string]any
		if err := json.Unmarshal([]byte(line), &frame); err != nil {
			t.Fatal(err)
		}
		if method, _ := frame["method"].(string); method == "session/update" {
			if _, hasID := frame["id"]; hasID {
				t.Fatalf("session/update must be a notification: %s", line)
			}
			updates = append(updates, frame)
			continue
		}
		if id, _ := frame["id"].(float64); id == 2 {
			loadRaw = line
			continue
		}
		if id, _ := frame["id"].(float64); id == 3 {
			listRaw = line
		}
	}
	if len(updates) != 2 {
		t.Fatalf("want 2 history replay updates before the load result, got %d in %q", len(updates), out.String())
	}
	assertChunk(t, updates[0], "acp-with-history", "user_message_chunk", "hello from fixture")
	assertChunk(t, updates[1], "acp-with-history", "agent_message_chunk", "hi back")

	var loaded struct {
		Result map[string]any `json:"result"`
		Error  *rpcError      `json:"error"`
	}
	if err := json.Unmarshal([]byte(loadRaw), &loaded); err != nil {
		t.Fatal(err)
	}
	if loaded.Error != nil {
		t.Fatalf("load error %+v", loaded.Error)
	}
	if _, ok := loaded.Result["sessionId"]; ok {
		t.Fatalf("LoadSessionResponse has no sessionId: %s", loadRaw)
	}
	if _, ok := loaded.Result["models"]; ok {
		t.Fatalf("models must be omitted with no configured model: %s", loadRaw)
	}
	modes := loaded.Result["modes"].(map[string]any)
	if modes["currentModeId"] != "default" {
		t.Fatalf("modes %#v", modes)
	}
	meta := loaded.Result["_meta"].(map[string]any)
	prov := meta["hermes"].(map[string]any)["sessionProvenance"].(map[string]any)
	if prov["acpSessionId"] != "acp-with-history" || prov["sessionKind"] != "root" {
		t.Fatalf("provenance %#v", prov)
	}
	if _, ok := prov["parentHermesSessionId"]; ok {
		t.Fatalf("null parent must be omitted: %#v", prov)
	}

	var listed struct {
		Result ListSessionsResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(listRaw), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Result.Sessions) != 1 || listed.Result.Sessions[0].SessionID != "acp-with-history" {
		t.Fatalf("list filters loosened after load: %+v", listed.Result.Sessions)
	}
}

func TestSessionLoadIgnoresNonACPSource(t *testing.T) {
	home := p10cHome(t)
	db := openFixture(t, home)
	proj := filepath.Join(home, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	// Official list includes local+created_source=acp; official _restore does not.
	insertSession(t, db, "local-acp", "local", "acp", "From list", proj, 100, 200, 0)
	if _, err := db.AppendMessage(store.Message{SessionID: "local-acp", Role: "user", Content: "listed but not loadable", Timestamp: 101}); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	listed, _ := rpcList(t, "{}")
	if len(listed.Sessions) != 1 || listed.Sessions[0].SessionID != "local-acp" {
		t.Fatalf("precondition list %+v", listed.Sessions)
	}

	req := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1}}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"session/load","params":{"sessionId":"local-acp","cwd":` + mustJSON(t, proj) + `,"mcpServers":[]}}` + "\n"
	var out bytes.Buffer
	if err := Serve(strings.NewReader(req), &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	var resp map[string]any
	if err := json.Unmarshal([]byte(lines[1]), &resp); err != nil {
		t.Fatal(err)
	}
	result, _ := resp["result"].(map[string]any)
	if _, err := resp["error"]; err || len(result) != 0 {
		t.Fatalf("non-acp source must be official empty success, got %s", lines[1])
	}
}

func TestSessionLoadSameProcessNewSession(t *testing.T) {
	p10cHome(t)
	pr, pw := io.Pipe()
	out := &syncBuffer{}
	done := make(chan error, 1)
	go func() { done <- Serve(pr, out) }()

	writeLine := func(s string) {
		t.Helper()
		if _, err := io.WriteString(pw, s+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	writeLine(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1}}`)
	writeLine(`{"jsonrpc":"2.0","id":2,"method":"session/new","params":{"cwd":".","mcpServers":[]}}`)

	// Wait until session/new has been written, then load the same id.
	var sid string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && sid == "" {
		lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
		if len(lines) >= 2 && strings.TrimSpace(lines[1]) != "" {
			var created struct {
				Result map[string]any `json:"result"`
			}
			if err := json.Unmarshal([]byte(lines[1]), &created); err == nil {
				sid, _ = created.Result["sessionId"].(string)
			}
		}
		if sid == "" {
			time.Sleep(5 * time.Millisecond)
		}
	}
	if sid == "" {
		_ = pw.Close()
		t.Fatalf("did not get session/new result: %q", out.String())
	}
	writeLine(`{"jsonrpc":"2.0","id":3,"method":"session/load","params":{"sessionId":` + mustJSON(t, sid) + `,"cwd":".","mcpServers":[]}}`)
	if err := pw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("empty in-memory load should have no replay updates, got %q", out.String())
	}
	var loaded struct {
		Result map[string]any `json:"result"`
		Error  *rpcError      `json:"error"`
	}
	if err := json.Unmarshal([]byte(lines[2]), &loaded); err != nil {
		t.Fatal(err)
	}
	if loaded.Error != nil {
		t.Fatalf("load error %+v", loaded.Error)
	}
	if _, ok := loaded.Result["modes"]; !ok {
		t.Fatalf("missing modes: %s", lines[2])
	}
	if _, ok := loaded.Result["models"]; ok {
		t.Fatalf("models must be omitted: %s", lines[2])
	}
	if _, ok := loaded.Result["_meta"]; ok {
		t.Fatalf("_meta must be omitted for an unpersisted probe: %s", lines[2])
	}
}

func TestSessionResumeAndForkStayMethodNotFound(t *testing.T) {
	p10cHome(t)
	for _, method := range []string{"session/resume", "session/fork"} {
		req := `{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":{"sessionId":"x","cwd":"."}}` + "\n"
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
			t.Fatalf("%s error %v", method, errObj)
		}
		if errObj["data"].(map[string]any)["method"] != method {
			t.Fatalf("%s data %v", method, errObj["data"])
		}
	}
}

func assertChunk(t *testing.T, frame map[string]any, sid, tag, text string) {
	t.Helper()
	params := frame["params"].(map[string]any)
	if params["sessionId"] != sid {
		t.Fatalf("sessionId %v", params["sessionId"])
	}
	update := params["update"].(map[string]any)
	if update["sessionUpdate"] != tag {
		t.Fatalf("sessionUpdate %v want %s", update["sessionUpdate"], tag)
	}
	content := update["content"].(map[string]any)
	if content["type"] != "text" || content["text"] != text {
		t.Fatalf("content %#v", content)
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}
