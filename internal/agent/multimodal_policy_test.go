package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/mcp"
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

func TestToolImageModeHonorsExplicitConfiguration(t *testing.T) {
	base := pyval.NewMap()
	base.Set("agent", pyval.NewMap())
	allow := toolImageMode(base, "openai", "gpt-test")
	if allow != nil {
		t.Fatalf("default mode = %v, want native-compatible nil", *allow)
	}
	base.Set("model", pyval.NewMap())
	model := pyval.NewMap()
	model.Set("supports_vision", false)
	base.Set("model", model)
	allow = toolImageMode(base, "openai", "gpt-test")
	if allow == nil || *allow {
		t.Fatalf("supports_vision=false = %v", allow)
	}
	model.Set("supports_vision", "true")
	allow = toolImageMode(base, "openai", "gpt-test")
	if allow == nil || !*allow {
		t.Fatalf("supports_vision=true = %v", allow)
	}
	agent := pyval.NewMap()
	agent.Set("image_input_mode", "text")
	base.Set("agent", agent)
	allow = toolImageMode(base, "openai", "gpt-test")
	if allow == nil || *allow {
		t.Fatalf("image_input_mode=text = %v", allow)
	}
}

func TestEvictStaleOutboundToolImagesUsesBatchesAndPreservesCanonical(t *testing.T) {
	messages := make([]chatcompletions.Message, 0, 25)
	for i := 0; i < 25; i++ {
		messages = append(messages, chatcompletions.Message{
			Role: "tool", ToolCallID: string(rune('a' + i)), Content: "full capture text",
			ToolSummary: "capture summary",
			Images:      []chatcompletions.Image{{MIME: "image/png", Base64: "QQ=="}},
		})
	}
	requestCopy := append([]chatcompletions.Message(nil), messages...)
	if got := EvictStaleOutboundToolImages(requestCopy); got != 8 {
		t.Fatalf("retired=%d, want 8", got)
	}
	for i, msg := range requestCopy {
		if i < 8 {
			if len(msg.Images) != 0 || !strings.HasPrefix(msg.Content, "[screenshot removed]") {
				t.Fatalf("old message %d not retired: %#v", i, msg)
			}
		} else if len(msg.Images) != 1 || msg.Content != "full capture text" {
			t.Fatalf("recent message %d changed: %#v", i, msg)
		}
	}
	for i, msg := range messages {
		if len(msg.Images) != 1 || msg.Content != "full capture text" {
			t.Fatalf("canonical message %d changed: %#v", i, msg)
		}
	}
}

func TestNonVisionLoopDropsToolImages(t *testing.T) {
	profile := t.TempDir()
	runtime := mcp.NewRuntime()
	defer runtime.Close()
	runtime.Add(mcp.ConnectMock("vision", []mcp.Tool{{Name: "capture"}}, func(context.Context, string, map[string]any) (string, error) {
		raw, err := json.Marshal(mcp.CallToolRawResult{Content: []mcp.ContentPart{
			{Type: "text", Text: "image summary"},
			{Type: "image", MIME: "image/png", Data: multimodalFixturePNG(t)},
		}})
		return string(raw), err
	}))
	runtime.SetProfileHome(profile)
	var requests []map[string]any
	client, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		requests = append(requests, body)
		if len(requests) == 1 {
			writeSSE(w, sseTool("call_image", "tool_call", `{"name":"mcp__vision__capture","arguments":{}}`)...)
			return
		}
		writeSSE(w, sseText("TEXT_ONLY", "stop"))
	})
	toolList, err := tools.OpenAITools([]string{"tool_call"})
	if err != nil {
		t.Fatal(err)
	}
	allow := false
	req := chatcompletions.NewOneshotRequest("text-model", "SYS", "capture", "medium", toolList)
	got, err := RunLoop(context.Background(), LoopOpts{
		Client: client, Request: req, MaxTurns: 4, AllowToolImages: &allow,
		ValidNames: []string{"tool_call"},
		ToolEnv: tools.Env{
			MCP: runtime, HermesHome: profile, ValidNames: []string{"tool_call"},
			Assembly: &tools.Assembly{Visible: []string{"tool_call"}, Deferred: []string{"mcp__vision__capture"}},
		},
	})
	if err != nil || got.Final != "TEXT_ONLY" || len(requests) != 2 {
		t.Fatalf("err=%v final=%q requests=%d", err, got.Final, len(requests))
	}
	raw, _ := json.Marshal(requests[1])
	if strings.Contains(string(raw), `"image_url"`) || !strings.Contains(string(raw), "image summary") {
		t.Fatalf("text-only request %s", raw)
	}
}

func TestComputerUseNonVisionPolicyReturnsActionableError(t *testing.T) {
	message := chatcompletions.Message{
		Role: "tool", Content: "capture body", ToolSummary: "capture summary",
		Images: []chatcompletions.Image{{MIME: "image/png", Base64: "QQ=="}},
	}
	allow := false
	applyToolImagePolicy(&message, "computer_use", &allow)
	if len(message.Images) != 0 || !strings.Contains(message.Content, "vision-capable model") || !strings.Contains(message.Content, "capture summary") {
		t.Fatalf("message %#v", message)
	}
}
