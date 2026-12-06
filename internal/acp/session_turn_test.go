package acp

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func TestPromptUnknownSessionIsRefusal(t *testing.T) {
	p10cHome(t)
	frames := rpcFrames(t, `{"jsonrpc":"2.0","id":1,"method":"session/prompt","params":{"sessionId":"missing","prompt":[{"type":"text","text":"hi"}]}}`+"\n")
	res := frames[0]["result"].(map[string]any)
	if res["stopReason"] != "refusal" {
		t.Fatalf("want refusal, got %#v", frames[0])
	}
}

func TestPromptEmptyIsEndTurn(t *testing.T) {
	p10cHome(t)
	s := &stdioServer{}
	frames := serveOn(t, s, `{"jsonrpc":"2.0","id":1,"method":"session/new","params":{"cwd":"."}}`+"\n")
	sid := frames[0]["result"].(map[string]any)["sessionId"].(string)
	frames = serveOn(t, s, `{"jsonrpc":"2.0","id":2,"method":"session/prompt","params":{"sessionId":`+mustJSON(t, sid)+`,"prompt":[]}}`+"\n")
	if frames[0]["result"].(map[string]any)["stopReason"] != "end_turn" {
		t.Fatalf("%#v", frames[0])
	}
}

func TestPromptRunsAgentLoopAgainstMock(t *testing.T) {
	home := p10cHome(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"c1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"MOCK_REPLY"},"finish_reason":"stop"}]}`)
	}))
	t.Cleanup(srv.Close)
	body := "model:\n  default: mock-model\n  provider: custom\n  base_url: " + srv.URL + "/v1\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CUSTOM_API_KEY", "TESTONLY-custom-key-0001")

	s := &stdioServer{}
	frames := serveOn(t, s, `{"jsonrpc":"2.0","id":1,"method":"session/new","params":{"cwd":"."}}`+"\n")
	sid := frames[0]["result"].(map[string]any)["sessionId"].(string)
	frames = serveOn(t, s, `{"jsonrpc":"2.0","id":2,"method":"session/prompt","params":{"sessionId":`+mustJSON(t, sid)+`,"prompt":[{"type":"text","text":"say hi"}]}}`+"\n")
	if len(frames) < 2 {
		t.Fatalf("want session/update + result, got %#v", frames)
	}
	var gotUpdate, gotResult map[string]any
	for _, f := range frames {
		if f["method"] == "session/update" {
			gotUpdate = f
		}
		if f["id"] != nil {
			gotResult = f
		}
	}
	if gotUpdate == nil || gotResult == nil {
		t.Fatalf("frames %#v", frames)
	}
	upd := gotUpdate["params"].(map[string]any)["update"].(map[string]any)
	if upd["sessionUpdate"] != "agent_message_chunk" {
		t.Fatalf("update %#v", upd)
	}
	if upd["content"].(map[string]any)["text"] != "MOCK_REPLY" {
		t.Fatalf("content %#v", upd["content"])
	}
	if gotResult["result"].(map[string]any)["stopReason"] != "end_turn" {
		t.Fatalf("result %#v", gotResult)
	}
}

func TestPromptAgainstMockOpenAIScript(t *testing.T) {
	home := p10cHome(t)
	logPath := filepath.Join(home, "mock.jsonl")
	cmd := exec.Command("python3", filepath.Join("..", "..", "scripts", "mock_openai.py"), "0")
	cmd.Env = append(os.Environ(), "MOCK_LOG="+logPath)
	// bind ephemeral: rewrite script invocation via httptest is enough; this test
	// still proves the script exists and speaks the same envelope by dialing a
	// subprocess on a free port selected by the OS.
	lnCmd := exec.Command("python3", "-c", "import socket; s=socket.socket(); s.bind(('127.0.0.1',0)); print(s.getsockname()[1]); s.close()")
	out, err := lnCmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	port := strings.TrimSpace(string(out))
	cmd = exec.Command("python3", filepath.Join("..", "..", "scripts", "mock_openai.py"), port)
	cmd.Env = append(os.Environ(), "MOCK_LOG="+logPath)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() })
	base := "http://127.0.0.1:" + port + "/v1"
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := http.Get(base + "/models")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("mock_openai.py did not become ready")
		}
		time.Sleep(50 * time.Millisecond)
	}
	body := "model:\n  default: mock-model\n  provider: custom\n  base_url: " + base + "\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CUSTOM_API_KEY", "TESTONLY-custom-key-0001")

	s := &stdioServer{}
	frames := serveOn(t, s, `{"jsonrpc":"2.0","id":1,"method":"session/new","params":{"cwd":"."}}`+"\n")
	sid := frames[0]["result"].(map[string]any)["sessionId"].(string)
	frames = serveOn(t, s, `{"jsonrpc":"2.0","id":2,"method":"session/prompt","params":{"sessionId":`+mustJSON(t, sid)+`,"prompt":[{"type":"text","text":"ping"}]}}`+"\n")
	var gotResult map[string]any
	for _, f := range frames {
		if f["id"] != nil {
			gotResult = f
		}
	}
	if gotResult["result"].(map[string]any)["stopReason"] != "end_turn" {
		t.Fatalf("%#v", gotResult)
	}
}

func TestPromptCancelNotificationYieldsCancelled(t *testing.T) {
	p10cHome(t)
	prev := promptTurn
	promptTurn = func(ctx context.Context, mem *memory, sessionID, userText string) (string, bool, error) {
		mem.mu.Lock()
		st := mem.sessions[sessionID]
		st.CancelRequested = true
		mem.sessions[sessionID] = st
		mem.mu.Unlock()
		return "", true, nil
	}
	t.Cleanup(func() { promptTurn = prev })
	s := &stdioServer{}
	frames := serveOn(t, s, `{"jsonrpc":"2.0","id":1,"method":"session/new","params":{"cwd":"."}}`+"\n")
	sid := frames[0]["result"].(map[string]any)["sessionId"].(string)
	frames = serveOn(t, s, `{"jsonrpc":"2.0","id":2,"method":"session/prompt","params":{"sessionId":`+mustJSON(t, sid)+`,"prompt":[{"type":"text","text":"hi"}]}}`+"\n")
	if frames[0]["result"].(map[string]any)["stopReason"] != "cancelled" {
		t.Fatalf("%#v", frames[0])
	}
}

func TestResumeReplaysHistoryAndCreatesWhenMissing(t *testing.T) {
	p10cHome(t)
	s := &stdioServer{}
	frames := serveOn(t, s, `{"jsonrpc":"2.0","id":1,"method":"session/new","params":{"cwd":"/tmp"}}`+"\n")
	sid := frames[0]["result"].(map[string]any)["sessionId"].(string)
	s.mem.mu.Lock()
	st := s.mem.sessions[sid]
	st.Messages = append(st.Messages, storeMsg("user", "So tell me the current state"))
	st.History = len(st.Messages)
	s.mem.sessions[sid] = st
	s.mem.mu.Unlock()

	frames = serveOn(t, s, `{"jsonrpc":"2.0","id":2,"method":"session/resume","params":{"sessionId":`+mustJSON(t, sid)+`,"cwd":"/tmp"}}`+"\n")
	var sawUser bool
	var result map[string]any
	for _, f := range frames {
		if f["method"] == "session/update" {
			upd := f["params"].(map[string]any)["update"].(map[string]any)
			if upd["sessionUpdate"] == "user_message_chunk" && upd["content"].(map[string]any)["text"] == "So tell me the current state" {
				sawUser = true
			}
		}
		if f["id"] != nil {
			result = f["result"].(map[string]any)
		}
	}
	if !sawUser {
		t.Fatalf("resume must replay history via session/update: %#v", frames)
	}
	if result["modes"] == nil {
		t.Fatalf("resume modes %#v", result)
	}
	if _, hasSID := result["sessionId"]; hasSID {
		t.Fatalf("ACP 0.9.0 ResumeSessionResponse has no sessionId: %#v", result)
	}

	frames = serveOn(t, s, `{"jsonrpc":"2.0","id":3,"method":"session/resume","params":{"sessionId":"brand-new","cwd":"."}}`+"\n")
	res := frames[0]["result"].(map[string]any)
	if res["modes"] == nil {
		t.Fatalf("missing resume creates session with modes %#v", frames[0])
	}
}

func TestForkCopiesHistoryAndUnknownIsEmpty(t *testing.T) {
	p10cHome(t)
	s := &stdioServer{}
	frames := serveOn(t, s, `{"jsonrpc":"2.0","id":1,"method":"session/new","params":{"cwd":"."}}`+"\n")
	sid := frames[0]["result"].(map[string]any)["sessionId"].(string)
	s.mem.mu.Lock()
	st := s.mem.sessions[sid]
	st.Messages = append(st.Messages, storeMsg("user", "fork me"), storeMsg("assistant", "ok"))
	st.History = len(st.Messages)
	st.Mode = "accept_edits"
	s.mem.sessions[sid] = st
	s.mem.mu.Unlock()

	frames = serveOn(t, s, `{"jsonrpc":"2.0","id":2,"method":"session/fork","params":{"sessionId":`+mustJSON(t, sid)+`,"cwd":"/work"}}`+"\n")
	res := frames[0]["result"].(map[string]any)
	newID, _ := res["sessionId"].(string)
	if newID == "" || newID == sid {
		t.Fatalf("fork sessionId %#v", res)
	}
	modes := res["modes"].(map[string]any)
	if modes["currentModeId"] != "accept_edits" {
		t.Fatalf("modes %#v", modes)
	}
	child := s.mem.sessions[newID]
	if child.ParentID != sid || len(child.Messages) != 2 || child.CWD != "/work" {
		t.Fatalf("child %#v", child)
	}

	frames = serveOn(t, s, `{"jsonrpc":"2.0","id":3,"method":"session/fork","params":{"sessionId":"nope","cwd":"."}}`+"\n")
	if frames[0]["result"].(map[string]any)["sessionId"] != "" {
		t.Fatalf("unknown fork %#v", frames[0])
	}
}

func storeMsg(role, content string) store.Message {
	return store.Message{Role: role, Content: content}
}
