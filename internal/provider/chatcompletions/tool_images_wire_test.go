package chatcompletions_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/provider/anthropicmessages"
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/provider/codexresponses"
	"github.com/syntrofic/hermes-agent-go/internal/provider/gemininative"
)

func toolImageRequest() chatcompletions.Request {
	return chatcompletions.Request{
		Model: "mock-model",
		Messages: []chatcompletions.Message{
			{Role: "user", Content: "capture"},
			{Role: "assistant", ToolCalls: []chatcompletions.ToolCall{{ID: "call_capture", Type: "function", Function: chatcompletions.ToolFunction{Name: "computer_use", Arguments: `{}`}}}},
			{Role: "tool", Name: "computer_use", ToolCallID: "call_capture", Content: "captured", Images: []chatcompletions.Image{{MIME: "image/png", Base64: "QQ=="}}},
		},
	}
}

func TestToolImageProviderWireRequests(t *testing.T) {
	t.Run("chat_completions", func(t *testing.T) {
		var got map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &got)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}]}`)
		}))
		defer srv.Close()
		req := toolImageRequest()
		req.Stream = false
		if _, err := (&chatcompletions.Client{BaseURL: srv.URL}).Complete(context.Background(), req); err != nil {
			t.Fatal(err)
		}
		assertToolImageWire(t, got, "messages")
	})
	t.Run("anthropic", func(t *testing.T) {
		var got map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &got)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn"}`)
		}))
		defer srv.Close()
		if _, err := (&anthropicmessages.Client{BaseURL: srv.URL, APIKey: "TESTONLY-anthropic-key-0001"}).Complete(context.Background(), toolImageRequest()); err != nil {
			t.Fatal(err)
		}
		assertToolImageWire(t, got, "messages")
	})
	t.Run("responses", func(t *testing.T) {
		var got map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &got)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"ok"}]}]}`)
		}))
		defer srv.Close()
		if _, err := (&codexresponses.Client{BaseURL: srv.URL + "/v1", APIKey: "TESTONLY-openai-key-0001"}).Complete(context.Background(), toolImageRequest()); err != nil {
			t.Fatal(err)
		}
		assertToolImageWire(t, got, "input")
	})
	t.Run("gemini", func(t *testing.T) {
		var got map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &got)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP"}]}`)
		}))
		defer srv.Close()
		req := toolImageRequest()
		req.Model = "gemini-3.8-flash"
		if _, err := (&gemininative.Client{BaseURL: srv.URL, APIKey: "TESTONLY-google-key-0001"}).Complete(context.Background(), req); err != nil {
			t.Fatal(err)
		}
		assertToolImageWire(t, got, "contents")
	})
}

func assertToolImageWire(t *testing.T, body map[string]any, key string) {
	t.Helper()
	raw, err := json.Marshal(body[key])
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{"call_capture", "QQ==", "captured"} {
		if !strings.Contains(text, want) {
			t.Fatalf("%s missing %q: %s", key, want, text)
		}
	}
}
