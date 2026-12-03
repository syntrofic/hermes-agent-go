package codexresponses

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

func TestEndpoint(t *testing.T) {
	if got := Endpoint("https://api.openai.com/v1"); got != "https://api.openai.com/v1/responses" {
		t.Fatalf("official host: %q", got)
	}
	if got := Endpoint("https://api.openai.com/v1/"); got != "https://api.openai.com/v1/responses" {
		t.Fatalf("trailing slash: %q", got)
	}
	if got := Endpoint("http://127.0.0.1:9/v1/responses"); got != "http://127.0.0.1:9/v1/responses" {
		t.Fatalf("already responses: %q", got)
	}
}

func TestRejectsReasoning(t *testing.T) {
	if !RejectsReasoning("gpt-4o") || !RejectsReasoning("openai/gpt-4o-mini") {
		t.Fatal("gpt-4o must reject reasoning")
	}
	if RejectsReasoning("gpt-5") || RejectsReasoning("o3-mini") {
		t.Fatal("reasoning families must not be classified as rejected")
	}
}

func TestConvertInputToolLoop(t *testing.T) {
	inst, input := ConvertInput([]chatcompletions.Message{
		{Role: "system", Content: "sys-text"},
		{Role: "user", Content: "read the note"},
		{Role: "assistant", ToolCalls: []chatcompletions.ToolCall{{
			ID: "call_1", Type: "function",
			Function: chatcompletions.ToolFunction{Name: "read_file", Arguments: `{"path":"note.txt"}`},
		}}},
		{Role: "tool", Name: "read_file", ToolCallID: "call_1", Content: "secret-payload"},
	})
	if inst != "sys-text" {
		t.Fatalf("instructions %q", inst)
	}
	if len(input) != 3 {
		t.Fatalf("input %d: %v", len(input), input)
	}
	if input[0]["type"] != "message" || input[0]["role"] != "user" {
		t.Fatalf("user %v", input[0])
	}
	if input[1]["type"] != "function_call" || input[1]["call_id"] != "call_1" || input[1]["name"] != "read_file" {
		t.Fatalf("function_call %v", input[1])
	}
	if input[2]["type"] != "function_call_output" || input[2]["call_id"] != "call_1" || input[2]["output"] != "secret-payload" {
		t.Fatalf("output %v", input[2])
	}
}

func TestCompleteStreamTextAndHeaders(t *testing.T) {
	var path, auth, accept string
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, auth, accept = r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("Accept")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		if strings.Contains(string(raw), "TESTONLY-") {
			t.Errorf("key in body")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: response.output_text.delta\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"HI\"}\n\n")
		_, _ = io.WriteString(w, "event: response.completed\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[{\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"HI\"}]}]}}\n\n")
	}))
	t.Cleanup(srv.Close)
	c := &Client{BaseURL: srv.URL + "/v1", APIKey: "TESTONLY-openai-key-0001"}
	res, err := c.Complete(context.Background(), chatcompletions.NewOneshotRequest(
		"gpt-4o", "sys-text", "hello", "medium", nil,
	))
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "HI" || res.FinishReason != "stop" {
		t.Fatalf("result %+v", res)
	}
	if path != "/v1/responses" {
		t.Fatalf("path %q", path)
	}
	if auth != "Bearer TESTONLY-openai-key-0001" {
		t.Fatalf("auth %q", auth)
	}
	if !strings.Contains(accept, "text/event-stream") {
		t.Fatalf("Accept %q", accept)
	}
	if body["model"] != "gpt-4o" {
		t.Fatalf("model %v", body["model"])
	}
	if body["stream"] != true {
		t.Fatalf("stream %v", body["stream"])
	}
	if body["store"] != false {
		t.Fatalf("store %v", body["store"])
	}
	if body["instructions"] != "sys-text" {
		t.Fatalf("instructions %v", body["instructions"])
	}
	if _, ok := body["reasoning"]; ok {
		t.Fatalf("gpt-4o must not send reasoning: %v", body["reasoning"])
	}
}

func TestCompleteStreamToolUse(t *testing.T) {
	var first map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &first)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: response.output_item.done\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.output_item.done\",\"item\":{\"type\":\"function_call\",\"call_id\":\"call_1\",\"name\":\"read_file\",\"arguments\":\"{\\\"path\\\":\\\"note.txt\\\"}\"}}\n\n")
		_, _ = io.WriteString(w, "event: response.completed\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[{\"type\":\"function_call\",\"call_id\":\"call_1\",\"name\":\"read_file\",\"arguments\":\"{\\\"path\\\":\\\"note.txt\\\"}\"}]}}\n\n")
	}))
	t.Cleanup(srv.Close)
	c := &Client{BaseURL: srv.URL + "/v1", APIKey: "TESTONLY-openai-key-0001"}
	res, err := c.Complete(context.Background(), chatcompletions.Request{
		Model:    "gpt-4o",
		Messages: []chatcompletions.Message{{Role: "user", Content: "read the note"}},
		Tools: []tools.OpenAITool{{
			Type: "function",
			Function: map[string]any{
				"name":        "read_file",
				"description": "read a file",
				"parameters":  map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}},
			},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.FinishReason != "tool_calls" || len(res.ToolCalls) != 1 {
		t.Fatalf("result %+v", res)
	}
	if res.ToolCalls[0].ID != "call_1" || res.ToolCalls[0].Function.Name != "read_file" {
		t.Fatalf("call %+v", res.ToolCalls[0])
	}
	if !strings.Contains(res.ToolCalls[0].Function.Arguments, "note.txt") {
		t.Fatalf("args %q", res.ToolCalls[0].Function.Arguments)
	}
	tools, _ := first["tools"].([]any)
	if len(tools) == 0 {
		t.Fatal("missing tools")
	}
	t0, _ := tools[0].(map[string]any)
	if t0["type"] != "function" || t0["name"] != "read_file" {
		t.Fatalf("tool shape %v", t0)
	}
	if _, ok := t0["parameters"]; !ok {
		t.Fatalf("parameters missing: %v", t0)
	}
	if first["tool_choice"] != "auto" || first["parallel_tool_calls"] != true {
		t.Fatalf("tool_choice/parallel %v %v", first["tool_choice"], first["parallel_tool_calls"])
	}
}

func TestCompleteJSONFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"JSON_OK"}]}]}`)
	}))
	t.Cleanup(srv.Close)
	c := &Client{BaseURL: srv.URL + "/v1", APIKey: "TESTONLY-openai-key-0001"}
	res, err := c.Complete(context.Background(), chatcompletions.Request{
		Model:    "gpt-4o",
		Messages: []chatcompletions.Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "JSON_OK" || res.FinishReason != "stop" {
		t.Fatalf("result %+v", res)
	}
}

func TestReasoningSentForGPT5(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"ok"}]}]}`)
	}))
	t.Cleanup(srv.Close)
	c := &Client{BaseURL: srv.URL + "/v1", APIKey: "TESTONLY-openai-key-0001"}
	_, err := c.Complete(context.Background(), chatcompletions.NewOneshotRequest("gpt-5", "sys", "hi", "medium", nil))
	if err != nil {
		t.Fatal(err)
	}
	rs, _ := body["reasoning"].(map[string]any)
	if rs["effort"] != "medium" || rs["summary"] != "auto" {
		t.Fatalf("reasoning %v", rs)
	}
}

func TestHTTPErrorDoesNotEchoKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"message":"bad TESTONLY-openai-key-0001","type":"invalid_request_error"}}`)
	}))
	t.Cleanup(srv.Close)
	c := &Client{BaseURL: srv.URL + "/v1", APIKey: "TESTONLY-openai-key-0001"}
	_, err := c.Complete(context.Background(), chatcompletions.Request{
		Model:    "gpt-4o",
		Messages: []chatcompletions.Message{{Role: "user", Content: "hi"}},
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), "TESTONLY-") {
		t.Fatalf("key leaked in error")
	}
	if !strings.Contains(err.Error(), "responses: HTTP 401:") {
		t.Fatalf("typography %q", err.Error())
	}
}

func TestMissingKeyIsNotSent(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	t.Cleanup(srv.Close)
	c := &Client{BaseURL: srv.URL + "/v1", APIKey: ""}
	_, err := c.Complete(context.Background(), chatcompletions.Request{
		Model:    "gpt-4o",
		Messages: []chatcompletions.Message{{Role: "user", Content: "hi"}},
	})
	if err == nil || !strings.Contains(err.Error(), "Set OPENAI_API_KEY") {
		t.Fatalf("err %v", err)
	}
	if called {
		t.Fatal("must not dial without a key")
	}
}

func TestConvertToolsShape(t *testing.T) {
	got := ConvertTools([]tools.OpenAITool{{
		Type: "function",
		Function: map[string]any{
			"name":        "read_file",
			"description": "read a file",
			"parameters":  map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}},
		},
	}})
	if got[0]["type"] != "function" || got[0]["strict"] != false {
		t.Fatalf("%v", got)
	}
}
