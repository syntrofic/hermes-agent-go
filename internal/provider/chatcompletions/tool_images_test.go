package chatcompletions_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/provider/anthropicmessages"
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/provider/codexresponses"
	"github.com/syntrofic/hermes-agent-go/internal/provider/gemininative"
)

func TestToolImageMessages(t *testing.T) {
	messages := []chatcompletions.Message{{
		Role: "tool", Name: "computer_use", ToolCallID: "call_1", Content: "captured",
		Images: []chatcompletions.Image{{MIME: "image/png", Base64: "QQ=="}},
	}}
	_, anthropicMessages := anthropicmessages.ConvertMessages(append([]chatcompletions.Message{
		{Role: "user", Content: "capture"},
		{Role: "assistant", ToolCalls: []chatcompletions.ToolCall{{ID: "call_1", Type: "function", Function: chatcompletions.ToolFunction{Name: "computer_use", Arguments: "{}"}}}},
	}, messages...))
	gemini, _ := gemininative.ConvertMessages(messages, true)
	_, codex := codexresponses.ConvertInput(messages)
	for _, tc := range []struct {
		name string
		got  any
		want string
	}{
		{"chat", messages, `[{"role":"tool","name":"computer_use","tool_call_id":"call_1","content":[{"type":"text","text":"captured"},{"type":"image_url","image_url":{"url":"data:image/png;base64,QQ=="}}]}]`},
		{"anthropic", anthropicMessages, `[{"role":"user","content":"capture"},{"role":"assistant","content":[{"type":"tool_use","id":"call_1","name":"computer_use","input":{}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_1","content":[{"type":"text","text":"captured"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"QQ=="}}]}]}]`},
		{"gemini", gemini, `[{"role":"user","parts":[{"functionResponse":{"name":"computer_use","id":"call_1","response":{"output":"captured"}}},{"inlineData":{"mimeType":"image/png","data":"QQ=="}}]}]`},
		{"codex", codex, `[{"type":"function_call_output","call_id":"call_1","output":[{"type":"input_text","text":"captured"},{"type":"input_image","image_url":"data:image/png;base64,QQ=="}]}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.got)
			if err != nil {
				t.Fatal(err)
			}
			var got, want any
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(tc.want), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %s, want %s", raw, tc.want)
			}
		})
	}
}
