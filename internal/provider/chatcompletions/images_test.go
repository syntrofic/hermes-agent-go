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

func TestImageMessages(t *testing.T) {
	messages := []chatcompletions.Message{{
		Role: "user", Content: "compare", Images: []chatcompletions.Image{{MIME: "image/png", Base64: "QQ=="}, {MIME: "image/jpeg", Base64: "Qg=="}},
	}}
	_, anthropic := anthropicmessages.ConvertMessages(messages)
	gemini, _ := gemininative.ConvertMessages(messages, false)
	_, codex := codexresponses.ConvertInput(messages)
	for _, tc := range []struct {
		name string
		got  any
		want string
	}{
		{"chat", messages, `[{"role":"user","content":[{"type":"text","text":"compare"},{"type":"image_url","image_url":{"url":"data:image/png;base64,QQ=="}},{"type":"image_url","image_url":{"url":"data:image/jpeg;base64,Qg=="}}]}]`},
		{"anthropic", anthropic, `[{"role":"user","content":[{"type":"text","text":"compare"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"QQ=="}},{"type":"image","source":{"type":"base64","media_type":"image/jpeg","data":"Qg=="}}]}]`},
		{"gemini", gemini, `[{"role":"user","parts":[{"text":"compare"},{"inlineData":{"mimeType":"image/png","data":"QQ=="}},{"inlineData":{"mimeType":"image/jpeg","data":"Qg=="}}]}]`},
		{"codex", codex, `[{"type":"message","role":"user","content":[{"type":"input_text","text":"compare"},{"type":"input_image","image_url":"data:image/png;base64,QQ=="},{"type":"input_image","image_url":"data:image/jpeg;base64,Qg=="}]}]`},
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
	messages[0].Role = "assistant"
	if raw, err := json.Marshal(messages[0]); err != nil || string(raw) != `{"role":"assistant","content":"compare"}` {
		t.Fatalf("unexpected assistant media: %s, %v", raw, err)
	}
	messages[0].Role = "tool"
	messages[0].ToolCallID = "call_1"
	raw, err := json.Marshal(messages[0])
	if err != nil || !json.Valid(raw) {
		t.Fatalf("tool media: %s, %v", raw, err)
	}
}
