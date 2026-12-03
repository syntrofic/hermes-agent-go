package chatcompletions

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

func TestEndpoint(t *testing.T) {
	cases := []struct{ in, want string }{
		{"http://127.0.0.1:18080", "http://127.0.0.1:18080/v1/chat/completions"},
		{"http://127.0.0.1:18080/", "http://127.0.0.1:18080/v1/chat/completions"},
		{"http://127.0.0.1:18080/v1", "http://127.0.0.1:18080/v1/chat/completions"},
		{"http://127.0.0.1:18080/v1/", "http://127.0.0.1:18080/v1/chat/completions"},
		{"http://127.0.0.1:18080/v1/chat/completions", "http://127.0.0.1:18080/v1/chat/completions"},
	}
	for _, tc := range cases {
		if got := Endpoint(tc.in); got != tc.want {
			t.Errorf("Endpoint(%q)=%q want %q", tc.in, got, tc.want)
		}
	}
}

func TestCompleteSSE(t *testing.T) {
	var gotPath, gotAccept, gotAuth, gotCT string
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAccept = r.Header.Get("Accept")
		gotAuth = r.Header.Get("Authorization")
		gotCT = r.Header.Get("Content-Type")
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"MOCK_\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"REPLY\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":1}}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL, APIKey: "sk-test-not-for-logging"}
	req := NewOneshotRequest("mock-model", "SYS", "say hi", "medium", nil)
	got, err := c.Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if got.Content != "MOCK_REPLY" {
		t.Fatalf("text=%q", got.Content)
	}
	if gotPath != "/v1/chat/completions" {
		t.Errorf("path %q", gotPath)
	}
	if gotAccept != "application/json" || gotCT != "application/json" {
		t.Errorf("Accept=%q Content-Type=%q", gotAccept, gotCT)
	}
	if gotAuth != "Bearer sk-test-not-for-logging" {
		t.Errorf("auth not sent")
	}
	var parsed Request
	if err := json.Unmarshal(body, &parsed); err != nil {
		t.Fatal(err)
	}
	if !parsed.Stream || parsed.StreamOptions == nil || !parsed.StreamOptions.IncludeUsage {
		t.Errorf("stream flags %+v", parsed)
	}
	if parsed.Model != "mock-model" || parsed.ReasoningEffort != "medium" {
		t.Errorf("model/effort %+v", parsed)
	}
	if len(parsed.Messages) != 2 || parsed.Messages[1].Content != "say hi" {
		t.Errorf("messages %+v", parsed.Messages)
	}
}

func TestOneshotRequestShapeVsGolden(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "golden", "chat_request_oneshot.json"))
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
		Method string `json:"method"`
		Path   string `json:"path"`
		Body   struct {
			Model           string             `json:"model"`
			ReasoningEffort string             `json:"reasoning_effort"`
			Stream          bool               `json:"stream"`
			StreamOptions   json.RawMessage    `json:"stream_options"`
			Messages        []Message          `json:"messages"`
			Tools           []tools.OpenAITool `json:"tools"`
		} `json:"body"`
	}
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	if g.Method != "POST" || g.Path != "/v1/chat/completions" {
		t.Fatalf("envelope %s %s", g.Method, g.Path)
	}
	gotTools, err := tools.OpenAITools(tools.DefaultOneshotNames)
	if err != nil {
		t.Fatal(err)
	}
	req := NewOneshotRequest(g.Body.Model, "SYSTEM_PLACEHOLDER", g.Body.Messages[1].Content, g.Body.ReasoningEffort, gotTools)
	if req.Model != g.Body.Model || req.Stream != g.Body.Stream || req.ReasoningEffort != g.Body.ReasoningEffort {
		t.Errorf("scalar mismatch model=%s stream=%v effort=%s", req.Model, req.Stream, req.ReasoningEffort)
	}
	if req.StreamOptions == nil || !req.StreamOptions.IncludeUsage {
		t.Error("stream_options.include_usage")
	}
	var so struct {
		IncludeUsage bool `json:"include_usage"`
	}
	if err := json.Unmarshal(g.Body.StreamOptions, &so); err != nil || !so.IncludeUsage {
		t.Errorf("golden stream_options %s", g.Body.StreamOptions)
	}
	if len(req.Messages) != 2 || req.Messages[0].Role != "system" || req.Messages[1].Role != "user" {
		t.Errorf("roles %+v", req.Messages)
	}
	if req.Messages[1].Content != "say hi" {
		t.Errorf("user %q", req.Messages[1].Content)
	}
	if len(req.Tools) != 18 || len(g.Body.Tools) != 18 {
		t.Fatalf("tools %d vs %d", len(req.Tools), len(g.Body.Tools))
	}
	for i := range req.Tools {
		gb, _ := json.Marshal(req.Tools[i])
		wb, _ := json.Marshal(g.Body.Tools[i])
		if string(gb) != string(wb) {
			t.Errorf("tool %d %s", i, req.Tools[i].Function["name"])
		}
	}
	// System prompt is environment-dependent; golden is a live capture, not a snapshot.
	if !strings.HasPrefix(g.Body.Messages[0].Content, "You are Hermes Agent, built by Nous Research.") {
		t.Error("golden system prompt prefix changed")
	}
}

func TestCompleteSSEToolCalls(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_1\",\"type\":\"function\",\"function\":{\"name\":\"read_file\",\"arguments\":\"\"}}]}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"{\\\"path\\\": \\\"a.txt\\\"}\"}}]}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL}
	got, err := c.Complete(context.Background(), NewOneshotRequest("mock-model", "SYS", "read a", "medium", nil))
	if err != nil {
		t.Fatal(err)
	}
	if got.Content != "" || got.FinishReason != "tool_calls" || len(got.ToolCalls) != 1 {
		t.Fatalf("%+v", got)
	}
	tc := got.ToolCalls[0]
	if tc.ID != "call_1" || tc.Function.Name != "read_file" || tc.Function.Arguments != `{"path": "a.txt"}` {
		t.Fatalf("tool call %+v", tc)
	}
}
