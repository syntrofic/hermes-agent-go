package anthropicmessages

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

func TestEndpointStripsTrailingV1(t *testing.T) {
	if got := Endpoint("https://api.anthropic.com"); got != "https://api.anthropic.com/v1/messages" {
		t.Fatalf("default %q", got)
	}
	if got := Endpoint("https://api.anthropic.com/v1"); got != "https://api.anthropic.com/v1/messages" {
		t.Fatalf("v1 %q", got)
	}
	if got := Endpoint("https://api.anthropic.com/v1/"); got != "https://api.anthropic.com/v1/messages" {
		t.Fatalf("v1slash %q", got)
	}
}

func TestNormalizeModelName(t *testing.T) {
	if got := NormalizeModelName("anthropic/claude-opus-4.6"); got != "claude-opus-4-6" {
		t.Fatalf("got %q", got)
	}
	if got := NormalizeModelName("claude-haiku-4.5"); got != "claude-haiku-4-5" {
		t.Fatalf("haiku %q", got)
	}
}

func TestConvertMessagesToolLoop(t *testing.T) {
	sys, msgs := ConvertMessages([]chatcompletions.Message{
		{Role: "system", Content: "SYS"},
		{Role: "user", Content: "read it"},
		{Role: "assistant", Content: "", ToolCalls: []chatcompletions.ToolCall{
			{ID: "toolu-1", Function: chatcompletions.ToolFunction{Name: "read_file", Arguments: `{"path":"a.txt"}`}},
		}},
		{Role: "tool", ToolCallID: "toolu-1", Content: "FILE"},
	})
	if sys != "SYS" {
		t.Fatalf("system %v", sys)
	}
	if len(msgs) != 3 {
		t.Fatalf("len %d %+v", len(msgs), msgs)
	}
	if msgs[0].Role != "user" || msgs[0].Content != "read it" {
		t.Fatalf("user %+v", msgs[0])
	}
	asst, ok := msgs[1].Content.([]any)
	if !ok || len(asst) != 1 {
		t.Fatalf("assistant %+v", msgs[1])
	}
	tu := asst[0].(map[string]any)
	if tu["type"] != "tool_use" || tu["id"] != "toolu-1" || tu["name"] != "read_file" {
		t.Fatalf("tool_use %+v", tu)
	}
	in, _ := tu["input"].(map[string]any)
	if in["path"] != "a.txt" {
		t.Fatalf("input %+v", in)
	}
	user, ok := msgs[2].Content.([]any)
	if !ok || len(user) != 1 {
		t.Fatalf("tool result msg %+v", msgs[2])
	}
	tr := user[0].(map[string]any)
	if tr["type"] != "tool_result" || tr["tool_use_id"] != "toolu-1" || tr["content"] != "FILE" {
		t.Fatalf("tool_result %+v", tr)
	}
}

func TestCompleteStreamTextAndHeaders(t *testing.T) {
	var gotPath, gotKey, gotVer, gotBeta, gotAuth string
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotKey = r.URL.Path, r.Header.Get("x-api-key")
		gotVer, gotBeta = r.Header.Get("anthropic-version"), r.Header.Get("anthropic-beta")
		gotAuth = r.Header.Get("Authorization")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"role\":\"assistant\",\"content\":[]}}\n\n")
		_, _ = io.WriteString(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
		_, _ = io.WriteString(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"HELLO\"}}\n\n")
		_, _ = io.WriteString(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
		_, _ = io.WriteString(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n")
		_, _ = io.WriteString(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	t.Cleanup(srv.Close)
	c := &Client{BaseURL: srv.URL, APIKey: "TESTONLY-anthropic-key-0001"}
	got, err := c.Complete(context.Background(), chatcompletions.NewOneshotRequest("anthropic/claude-haiku-4.5", "SYS", "hi", "medium", nil))
	if err != nil {
		t.Fatal(err)
	}
	if got.Content != "HELLO" || got.FinishReason != "stop" {
		t.Fatalf("result %+v", got)
	}
	if gotPath != "/v1/messages" {
		t.Fatalf("path %q", gotPath)
	}
	if gotKey != "TESTONLY-anthropic-key-0001" || gotAuth != "" {
		t.Fatal("expected x-api-key only, no Authorization")
	}
	if gotVer != APIVersion || !strings.Contains(gotBeta, InterleavedBeta) || !strings.Contains(gotBeta, ToolStreamingBeta) {
		t.Fatalf("version=%q beta=%q", gotVer, gotBeta)
	}
	if body["model"] != "claude-haiku-4-5" || body["stream"] != true || body["max_tokens"] != float64(DefaultMaxTokens) {
		t.Fatalf("body %v", body)
	}
	if body["system"] != "SYS" {
		t.Fatalf("system %v", body["system"])
	}
	if strings.Contains(string(mustJSON(body)), "TESTONLY-") {
		t.Fatal("key leaked into body")
	}
}

func TestCompleteStreamToolUse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_1\",\"name\":\"read_file\",\"input\":{}}}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"path\\\":\\\"a.txt\\\"}\"}}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"}}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"message_stop\"}\n\n")
	}))
	t.Cleanup(srv.Close)
	toolsList, err := tools.OpenAITools([]string{"read_file"})
	if err != nil {
		t.Fatal(err)
	}
	c := &Client{BaseURL: srv.URL, APIKey: "TESTONLY-anthropic-key-0001"}
	got, err := c.Complete(context.Background(), chatcompletions.NewOneshotRequest("claude-haiku-4-5", "SYS", "read", "medium", toolsList))
	if err != nil {
		t.Fatal(err)
	}
	if got.FinishReason != "tool_calls" || len(got.ToolCalls) != 1 {
		t.Fatalf("result %+v", got)
	}
	tc := got.ToolCalls[0]
	if tc.ID != "toolu_1" || tc.Function.Name != "read_file" || !strings.Contains(tc.Function.Arguments, "a.txt") {
		t.Fatalf("tool %+v", tc)
	}
}

func TestCompleteJSONFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"content":[{"type":"text","text":"JSON_OK"}],"stop_reason":"end_turn"}`)
	}))
	t.Cleanup(srv.Close)
	c := &Client{BaseURL: srv.URL, APIKey: "TESTONLY-anthropic-key-0001"}
	got, err := c.Complete(context.Background(), chatcompletions.NewOneshotRequest("claude-haiku-4-5", "SYS", "hi", "medium", nil))
	if err != nil || got.Content != "JSON_OK" {
		t.Fatalf("got %+v err %v", got, err)
	}
}

func TestMissingKeyIsNotSentAsOAuth(t *testing.T) {
	if IsOAuthToken("TESTONLY-anthropic-key-0001") {
		t.Fatal("fixture must not classify as OAuth")
	}
	if !IsOAuthToken("sk-ant-oat-TESTONLY") || IsOAuthToken("sk-ant-api-TESTONLY") {
		t.Fatal("oauth detector mismatch")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-ant-oat-TESTONLY" {
			t.Errorf("auth=%q", r.Header.Get("Authorization"))
		}
		if r.Header.Get("x-api-key") != "" {
			t.Errorf("x-api-key must not be set for OAuth")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"role\":\"assistant\",\"content\":[]}}\n\n")
		_, _ = io.WriteString(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
		_, _ = io.WriteString(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"OAUTH_OK\"}}\n\n")
		_, _ = io.WriteString(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
		_, _ = io.WriteString(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n")
		_, _ = io.WriteString(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, APIKey: "sk-ant-oat-TESTONLY"}
	got, err := c.Complete(context.Background(), chatcompletions.NewOneshotRequest("claude-haiku-4-5", "S", "u", "medium", nil))
	if err != nil || got.Content != "OAUTH_OK" {
		t.Fatalf("got %+v err %v", got, err)
	}
}

func TestConvertToolsInputSchema(t *testing.T) {
	list, err := tools.OpenAITools([]string{"read_file"})
	if err != nil {
		t.Fatal(err)
	}
	got := convertTools(list)
	if len(got) != 1 || got[0].Name != "read_file" || got[0].InputSchema["type"] != "object" {
		t.Fatalf("%+v", got)
	}
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}
