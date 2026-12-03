package gemininative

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

func TestNormalizeBaseURL(t *testing.T) {
	if got := NormalizeBaseURL(""); got != DefaultBaseURL {
		t.Fatalf("empty: %q", got)
	}
	if got := NormalizeBaseURL("http://127.0.0.1:9"); got != "http://127.0.0.1:9/v1beta" {
		t.Fatalf("host root: %q", got)
	}
	if got := NormalizeBaseURL("https://generativelanguage.googleapis.com/v1beta/"); got != "https://generativelanguage.googleapis.com/v1beta" {
		t.Fatalf("keep v1beta: %q", got)
	}
	if got := NormalizeBaseURL("https://aiplatform.googleapis.com"); got != "https://aiplatform.googleapis.com/v1beta1/publishers/google" {
		t.Fatalf("express: %q", got)
	}
}

func TestBareModelID(t *testing.T) {
	if got := BareModelID("google/gemini-2.5-flash"); got != "gemini-2.5-flash" {
		t.Fatalf("got %q", got)
	}
	if got := BareModelID("gemini/gemini-2.5-flash"); got != "gemini-2.5-flash" {
		t.Fatalf("got %q", got)
	}
	if RequiresToolCallIDs("gemini-2.5-flash") {
		t.Fatal("2.5 must not require tool call ids")
	}
	if !RequiresToolCallIDs("gemini-3.8-flash") {
		t.Fatal("3.x must require tool call ids")
	}
}

func TestConvertMessagesToolLoop(t *testing.T) {
	msgs := []chatcompletions.Message{
		{Role: "system", Content: "sys-text"},
		{Role: "user", Content: "read the note"},
		{Role: "assistant", ToolCalls: []chatcompletions.ToolCall{{
			ID: "call_1", Type: "function",
			Function: chatcompletions.ToolFunction{Name: "read_file", Arguments: `{"path":"note.txt"}`},
		}}},
		{Role: "tool", Name: "read_file", ToolCallID: "call_1", Content: "secret-payload"},
	}
	contents, sys := ConvertMessages(msgs, false)
	if sys == nil {
		t.Fatal("missing systemInstruction")
	}
	if got := sys["role"]; got != "system" {
		t.Fatalf("system role %v", got)
	}
	if len(contents) != 3 {
		t.Fatalf("contents %d: %v", len(contents), contents)
	}
	if contents[1]["role"] != "model" {
		t.Fatalf("assistant role %v", contents[1]["role"])
	}
	parts, _ := contents[1]["parts"].([]any)
	fc, _ := parts[0].(map[string]any)
	call, _ := fc["functionCall"].(map[string]any)
	if call["name"] != "read_file" {
		t.Fatalf("functionCall %v", call)
	}
	if _, ok := call["id"]; ok {
		t.Fatalf("gemini 2.x must not send functionCall.id: %v", call)
	}
	if fc["thoughtSignature"] != SkipThoughtSignature {
		t.Fatalf("signature %v", fc["thoughtSignature"])
	}
	uparts, _ := contents[2]["parts"].([]any)
	fr, _ := uparts[0].(map[string]any)
	resp, _ := fr["functionResponse"].(map[string]any)
	if resp["name"] != "read_file" {
		t.Fatalf("functionResponse %v", resp)
	}
	inner, _ := resp["response"].(map[string]any)
	if inner["output"] != "secret-payload" {
		t.Fatalf("output %v", inner)
	}
}

func TestCompleteStreamTextAndHeaders(t *testing.T) {
	var path, rawQuery, auth, googKey, accept string
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, rawQuery = r.URL.Path, r.URL.RawQuery
		auth = r.Header.Get("Authorization")
		googKey = r.Header.Get("x-goog-api-key")
		accept = r.Header.Get("Accept")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		if strings.Contains(string(raw), "TESTONLY-") {
			t.Errorf("key in body")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"HI\"}]},\"finishReason\":\"STOP\"}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	c := &Client{BaseURL: srv.URL, APIKey: "TESTONLY-google-key-0001"}
	res, err := c.Complete(context.Background(), chatcompletions.NewOneshotRequest(
		"google/gemini-2.5-flash", "sys-text", "hello", "medium", nil,
	))
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "HI" || res.FinishReason != "stop" {
		t.Fatalf("result %+v", res)
	}
	if path != "/v1beta/models/gemini-2.5-flash:streamGenerateContent" {
		t.Fatalf("path %q", path)
	}
	if rawQuery != "alt=sse" {
		t.Fatalf("query %q (must be alt=sse, no key)", rawQuery)
	}
	if auth != "" {
		t.Fatalf("Authorization must not be set: %q", auth)
	}
	if googKey != "TESTONLY-google-key-0001" {
		t.Fatalf("x-goog-api-key %q", googKey)
	}
	if !strings.Contains(accept, "text/event-stream") {
		t.Fatalf("Accept %q", accept)
	}
	if _, ok := body["model"]; ok {
		t.Fatalf("model must be in the URL, not the body: %v", body)
	}
	if _, ok := body["systemInstruction"]; !ok {
		t.Fatal("missing systemInstruction")
	}
	gen, _ := body["generationConfig"].(map[string]any)
	if gen["maxOutputTokens"] != float64(DefaultMaxOutputTokens) {
		t.Fatalf("maxOutputTokens %v", gen["maxOutputTokens"])
	}
	tc, _ := gen["thinkingConfig"].(map[string]any)
	if tc["includeThoughts"] != true {
		t.Fatalf("thinkingConfig %v", tc)
	}
}

func TestCompleteStreamToolUse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"candidates\":[{\"content\":{\"parts\":[{\"functionCall\":{\"name\":\"read_file\",\"args\":{\"path\":\"note.txt\"}}}]},\"finishReason\":\"STOP\"}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	c := &Client{BaseURL: srv.URL, APIKey: "TESTONLY-google-key-0001"}
	res, err := c.Complete(context.Background(), chatcompletions.Request{
		Model:    "gemini-2.5-flash",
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
	if res.ToolCalls[0].Function.Name != "read_file" {
		t.Fatalf("name %q", res.ToolCalls[0].Function.Name)
	}
	if !strings.Contains(res.ToolCalls[0].Function.Arguments, "note.txt") {
		t.Fatalf("args %q", res.ToolCalls[0].Function.Arguments)
	}
}

func TestCompleteJSONFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"candidates":[{"content":{"parts":[{"text":"JSON_OK"}]},"finishReason":"STOP"}]}`)
	}))
	t.Cleanup(srv.Close)
	c := &Client{BaseURL: srv.URL, APIKey: "TESTONLY-google-key-0001"}
	res, err := c.Complete(context.Background(), chatcompletions.Request{
		Model:    "gemini-2.5-flash",
		Messages: []chatcompletions.Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "JSON_OK" || res.FinishReason != "stop" {
		t.Fatalf("result %+v", res)
	}
}

func TestConvertToolsJSONSchema(t *testing.T) {
	toolsList := []tools.OpenAITool{{
		Type: "function",
		Function: map[string]any{
			"name":        "read_file",
			"description": "read a file",
			"parameters":  map[string]any{"type": "object", "$schema": "https://json-schema.org/draft/2020-12/schema", "properties": map[string]any{"path": map[string]any{"type": "string"}}},
		},
	}}
	got := ConvertTools(toolsList, true)
	decl := got[0]["functionDeclarations"].([]map[string]any)[0]
	if _, ok := decl["parameters"]; ok {
		t.Fatalf("v1beta must use parametersJsonSchema, got %v", decl)
	}
	schema, _ := decl["parametersJsonSchema"].(map[string]any)
	if _, ok := schema["$schema"]; ok {
		t.Fatalf("$schema must be dropped: %v", schema)
	}
	if schema["type"] != "object" {
		t.Fatalf("schema %v", schema)
	}
	legacy := ConvertTools(toolsList, false)
	legDecl := legacy[0]["functionDeclarations"].([]map[string]any)[0]
	if _, ok := legDecl["parameters"]; !ok {
		t.Fatalf("non-v1beta must use parameters: %v", legDecl)
	}
}

func TestHTTPErrorDoesNotEchoKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"status":"UNAUTHENTICATED","message":"bad TESTONLY-google-key-0001"}}`)
	}))
	t.Cleanup(srv.Close)
	c := &Client{BaseURL: srv.URL, APIKey: "TESTONLY-google-key-0001"}
	_, err := c.Complete(context.Background(), chatcompletions.Request{
		Model:    "gemini-2.5-flash",
		Messages: []chatcompletions.Message{{Role: "user", Content: "hi"}},
	})
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	if strings.Contains(msg, "TESTONLY-") {
		t.Fatalf("key leaked in error")
	}
	if !strings.Contains(msg, "Gemini HTTP 401 (UNAUTHENTICATED):") {
		t.Fatalf("typography %q", msg)
	}
}

func TestMissingKeyIsNotSent(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	}))
	t.Cleanup(srv.Close)
	c := &Client{BaseURL: srv.URL, APIKey: ""}
	_, err := c.Complete(context.Background(), chatcompletions.Request{
		Model:    "gemini-2.5-flash",
		Messages: []chatcompletions.Message{{Role: "user", Content: "hi"}},
	})
	if err == nil || !strings.Contains(err.Error(), "Gemini native client requires an API key") {
		t.Fatalf("err %v", err)
	}
	if called {
		t.Fatal("must not dial without a key")
	}
}
