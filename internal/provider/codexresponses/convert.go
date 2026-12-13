package codexresponses

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

// Official DEFAULT_AGENT_IDENTITY (used when instructions would otherwise be empty).
const DefaultInstructions = "You are Hermes Agent, built by Nous Research. Be direct: match the length of your reply to the weight of the ask " +
	"— a one-line question gets a one-line answer, and finished work gets a short report of what changed, what's " +
	"verified, and what's left, never a replay of the process. No filler (\"Great question,\" \"I'd be happy to\"), no " +
	"restating the request back, no re-summarizing what you already said, no narrating tool calls the user can see. " +
	"Plain claims over adjectives; when unsure, say so plainly. Agree because it's right, not because the user said " +
	"it. Depth is earned — give it when the user asks for detail, teaches, or the stakes demand it, not by default."

const maxCallIDLen = 64

// BareModel strips a vendor prefix for reasoning classification (the wire model stays intact).
func BareModel(model string) string {
	name := strings.TrimSpace(model)
	if i := strings.LastIndex(name, "/"); i >= 0 && i+1 < len(name) {
		return name[i+1:]
	}
	return name
}

// RejectsReasoning is official openai_model_rejects_reasoning (RE2 has no lookahead,
// so the official `(?:gpt-4(?![0-9]))` alternative is written as a prefix check).
func RejectsReasoning(model string) bool {
	name := strings.ToLower(BareModel(model))
	name = strings.TrimPrefix(name, "ft:")
	if strings.HasPrefix(name, "gpt-3.5") || strings.HasPrefix(name, "chatgpt-") {
		return true
	}
	if strings.HasPrefix(name, "gpt-4") {
		rest := name[len("gpt-4"):]
		return rest == "" || rest[0] < '0' || rest[0] > '9'
	}
	return false
}

// Endpoint joins official `{base}/responses` (`https://api.openai.com/v1` → `/v1/responses`).
func Endpoint(baseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(base, "/responses") {
		return base
	}
	if strings.HasSuffix(base, "/v1") {
		return base + "/responses"
	}
	return base + "/v1/responses"
}

func clampCallID(id string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return ""
	}
	if len(id) <= maxCallIDLen {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return "call_" + hex.EncodeToString(sum[:16])
}

func coerceArgs(arguments string) string {
	s := strings.TrimSpace(arguments)
	if s == "" {
		return "{}"
	}
	return s
}

// ConvertTools is official _responses_tools.
func ConvertTools(toolsList []tools.OpenAITool) []map[string]any {
	var out []map[string]any
	for _, t := range toolsList {
		fn := t.Function
		name, _ := fn["name"].(string)
		if strings.TrimSpace(name) == "" {
			continue
		}
		desc, _ := fn["description"].(string)
		params := fn["parameters"]
		if params == nil {
			params = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		strict := false
		if b, ok := fn["strict"].(bool); ok {
			strict = b
		}
		out = append(out, map[string]any{
			"type":        "function",
			"name":        name,
			"description": desc,
			"strict":      strict,
			"parameters":  params,
		})
	}
	return out
}

// ConvertInput is the oneshot subset of official _chat_messages_to_responses_input
// (generic api.openai.com wire: string content shorthand, no Codex-backend typed parts,
// no encrypted-reasoning / compaction replay).
func ConvertInput(msgs []chatcompletions.Message) (instructions string, input []map[string]any) {
	rest := msgs
	if len(msgs) > 0 && msgs[0].Role == "system" {
		instructions = strings.TrimSpace(msgs[0].Content)
		rest = msgs[1:]
	}
	for _, msg := range rest {
		switch msg.Role {
		case "system":
			// Later system turns are not official instructions; skip (oneshot has one leading system).
			continue
		case "user":
			var content any = msg.Content
			if len(msg.Images) > 0 {
				parts := []any{}
				if msg.Content != "" {
					parts = append(parts, map[string]any{"type": "input_text", "text": msg.Content})
				}
				for _, img := range msg.Images {
					parts = append(parts, map[string]any{"type": "input_image", "image_url": img.DataURL()})
				}
				content = parts
			}
			input = append(input, map[string]any{"type": "message", "role": "user", "content": content})
		case "assistant":
			if text := msg.Content; strings.TrimSpace(text) != "" || len(msg.ToolCalls) == 0 {
				if strings.TrimSpace(text) != "" {
					input = append(input, map[string]any{"type": "message", "role": "assistant", "content": text})
				}
			}
			for i, tc := range msg.ToolCalls {
				name := tc.Function.Name
				if strings.TrimSpace(name) == "" {
					continue
				}
				id := clampCallID(tc.ID)
				if id == "" {
					id = clampCallID("call_" + name + "_" + strings.TrimSpace(tc.Function.Arguments) + "_" + strconv.Itoa(i))
					if id == "" {
						id = "call_" + strconv.Itoa(i)
					}
				}
				input = append(input, map[string]any{
					"type":      "function_call",
					"call_id":   id,
					"name":      name,
					"arguments": coerceArgs(tc.Function.Arguments),
				})
			}
		case "tool", "function":
			id := clampCallID(msg.ToolCallID)
			if id == "" {
				continue
			}
			var output any = msg.Content
			if len(msg.Images) > 0 {
				parts := []any{}
				if msg.Content != "" {
					parts = append(parts, map[string]any{"type": "input_text", "text": msg.Content})
				}
				for _, img := range msg.Images {
					parts = append(parts, map[string]any{"type": "input_image", "image_url": img.DataURL()})
				}
				output = parts
			}
			input = append(input, map[string]any{
				"type":    "function_call_output",
				"call_id": id,
				"output":  output,
			})
		}
	}
	return instructions, input
}

// BuildRequest is official ResponsesApiTransport.build_kwargs for the oneshot API-key subset.
func BuildRequest(req chatcompletions.Request) map[string]any {
	instructions, input := ConvertInput(req.Messages)
	if strings.TrimSpace(instructions) == "" {
		instructions = DefaultInstructions
	}
	payload := map[string]any{
		"model":        req.Model,
		"instructions": instructions,
		"input":        input,
		"store":        false,
		"stream":       true,
	}
	if tools := ConvertTools(req.Tools); len(tools) > 0 {
		payload["tools"] = tools
		payload["tool_choice"] = "auto"
		payload["parallel_tool_calls"] = true
	}
	if !RejectsReasoning(req.Model) {
		effort := strings.TrimSpace(req.ReasoningEffort)
		if effort == "" {
			effort = "medium"
		}
		payload["reasoning"] = map[string]any{"effort": effort, "summary": "auto"}
		if effort != "none" {
			payload["include"] = []string{"reasoning.encrypted_content"}
		} else {
			payload["include"] = []any{}
		}
	}
	return payload
}
