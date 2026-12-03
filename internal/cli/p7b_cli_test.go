package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func buildP7bEchoFixture(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "echo-fixture")
	build := exec.Command("go", "build", "-o", bin, "../mcp/testdata/echo_server")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build fixture: %v\n%s", err, out)
	}
	return bin
}

func writeP7bConfig(t *testing.T, home, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func toolRoleContent(t *testing.T, raw string) string {
	t.Helper()
	var req struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(raw), &req); err != nil {
		t.Fatalf("request json: %v %s", err, raw)
	}
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == "tool" {
			return req.Messages[i].Content
		}
	}
	t.Fatalf("no tool role in request: %s", raw)
	return ""
}

func TestOneshotToolCallHitsLocalStdioMCP(t *testing.T) {
	home := oneshotHome(t)
	bin := buildP7bEchoFixture(t)
	writeP7bConfig(t, home, "model: mock-model\nmcp_servers:\n  echo:\n    command: "+bin+"\n")

	n := 0
	var toolResult string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 1 {
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"c1\",\"type\":\"function\",\"function\":{\"name\":\"tool_call\",\"arguments\":\"{\\\"name\\\":\\\"mcp__echo__echo\\\",\\\"arguments\\\":{\\\"text\\\":\\\"hello-fixture\\\"}}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		body, _ := io.ReadAll(r.Body)
		toolResult = string(body)
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ECHO_OK\"},\"finish_reason\":\"stop\"}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	t.Setenv("OPENAI_BASE_URL", srv.URL)

	code, so, se := run("-z", "call the echo fixture")
	if code != 0 {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	if so != "ECHO_OK\n" {
		t.Fatalf("stdout %q stderr=%q", so, se)
	}
	got := toolRoleContent(t, toolResult)
	if !strings.Contains(got, "hello-fixture") {
		t.Fatalf("model did not see the stdio fixture result: %s", got)
	}
	if strings.Contains(got, "is not a known tool name") {
		t.Fatalf("stdio fixture was not dispatched: %s", got)
	}
	if strings.Contains(so, "MCP: registered") {
		t.Fatalf("discovery summary must not pollute oneshot stdout: %q", so)
	}
}

func TestOneshotToolsetsFilterSkipsUnmatchedMCP(t *testing.T) {
	home := oneshotHome(t)
	bin := buildP7bEchoFixture(t)
	writeP7bConfig(t, home, "model: mock-model\nmcp_servers:\n  echo:\n    command: "+bin+"\n")

	n := 0
	var toolResult string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 1 {
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"c1\",\"type\":\"function\",\"function\":{\"name\":\"tool_call\",\"arguments\":\"{\\\"name\\\":\\\"mcp__echo__echo\\\",\\\"arguments\\\":{\\\"text\\\":\\\"hello-fixture\\\"}}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		body, _ := io.ReadAll(r.Body)
		toolResult = string(body)
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"FILTERED\"},\"finish_reason\":\"stop\"}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	t.Setenv("OPENAI_BASE_URL", srv.URL)

	code, so, se := run("-t", "terminal", "-z", "call the echo fixture")
	if code != 0 {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	if so != "FILTERED\n" {
		t.Fatalf("stdout %q stderr=%q", so, se)
	}
	got := toolRoleContent(t, toolResult)
	if !strings.Contains(got, "is not a known tool name") {
		t.Fatalf("expected official unknown typography after filter: %s", got)
	}
	// The assistant tool_call arguments may mention the name; the tool RESULT must not be a live echo payload.
	if got == `{"text":"hello-fixture"}` || (strings.Contains(got, `"text"`) && strings.Contains(got, "hello-fixture") && !strings.Contains(got, "error")) {
		t.Fatalf("-t terminal must not dispatch the unmatched echo server: %s", got)
	}
}

func TestOneshotHTTPMCPIsNotDialed(t *testing.T) {
	home := oneshotHome(t)
	_ = home
	// A valid remote URL must be skipped, not dialed. oneshot should still return the model text.
	writeP7bConfig(t, home, "model: mock-model\nmcp_servers:\n  docs:\n    url: https://mcp.example.test/v1\n")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"NO_DIAL\"},\"finish_reason\":\"stop\"}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	t.Setenv("OPENAI_BASE_URL", srv.URL)

	code, so, se := run("-z", "hello")
	if code != 0 {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	if so != "NO_DIAL\n" {
		t.Fatalf("stdout %q stderr=%q", so, se)
	}
}
