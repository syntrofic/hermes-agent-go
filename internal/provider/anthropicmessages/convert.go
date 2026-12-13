package anthropicmessages

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

const (
	emptyTextPlaceholder = "(empty)"
	emptyMessage         = "(empty message)"
	// DefaultMaxTokens is the official AnthropicTransport build_kwargs default.
	DefaultMaxTokens  = 16384
	APIVersion        = "2023-06-01"
	ToolStreamingBeta = "fine-grained-tool-streaming-2025-05-14"
	InterleavedBeta   = "interleaved-thinking-2025-05-14"
)

var nonToolID = regexp.MustCompile(`[^a-zA-Z0-9_-]`)

// NormalizeModelName is official normalize_model_name (preserve_dots=false).
func NormalizeModelName(model string) string {
	if strings.HasPrefix(strings.ToLower(model), "anthropic/") {
		model = model[len("anthropic/"):]
	}
	if strings.HasPrefix(strings.ToLower(model), "claude-") {
		model = strings.ReplaceAll(model, ".", "-")
	}
	return model
}

// SanitizeToolID is official _sanitize_tool_id.
func SanitizeToolID(id string) string {
	s := nonToolID.ReplaceAllString(id, "_")
	if s == "" {
		return "tool_0"
	}
	return s
}

// IsOAuthToken is official _is_oauth_token. Console API-key families stay on x-api-key.
func IsOAuthToken(key string) bool {
	if key == "" || strings.HasPrefix(key, "sk-ant-api") || strings.HasPrefix(key, "sk-ant-usr") ||
		strings.HasPrefix(key, "sk-ant-svc") || strings.HasPrefix(key, "sk-ant-admin") {
		return false
	}
	return strings.HasPrefix(key, "sk-ant-") || strings.HasPrefix(key, "eyJ") || strings.HasPrefix(key, "cc-")
}

type wireTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"input_schema"`
}

func convertTools(toolsList []tools.OpenAITool) []wireTool {
	var out []wireTool
	seen := map[string]bool{}
	for _, t := range toolsList {
		fn := t.Function
		if fn == nil {
			continue
		}
		name, _ := fn["name"].(string)
		if name == "" {
			continue
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		desc, _ := fn["description"].(string)
		out = append(out, wireTool{
			Name:        name,
			Description: desc,
			InputSchema: normalizeInputSchema(fn["parameters"]),
		})
	}
	return out
}

func normalizeInputSchema(schema any) map[string]any {
	m, ok := schema.(map[string]any)
	if !ok || m == nil {
		return map[string]any{"type": "object", "properties": map[string]any{}}
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		if k == "oneOf" || k == "allOf" || k == "anyOf" {
			continue
		}
		out[k] = v
	}
	if typ, _ := out["type"].(string); typ == "object" {
		if _, ok := out["properties"].(map[string]any); !ok {
			out["properties"] = map[string]any{}
		}
	}
	if len(out) == 0 {
		return map[string]any{"type": "object", "properties": map[string]any{}}
	}
	return out
}

type wireMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

func textBlock(text string) map[string]any {
	return map[string]any{"type": "text", "text": text}
}

func parseToolArgs(raw string) any {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return map[string]any{}
	}
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil || v == nil {
		return map[string]any{}
	}
	return v
}

func concatContent(prev, curr any) any {
	return append(asBlocks(prev), asBlocks(curr)...)
}

func asBlocks(c any) []any {
	if s, ok := c.(string); ok {
		return []any{textBlock(s)}
	}
	switch t := c.(type) {
	case []any:
		return append([]any(nil), t...)
	case []map[string]any:
		out := make([]any, len(t))
		for i, b := range t {
			out[i] = b
		}
		return out
	default:
		return []any{}
	}
}

func blockType(b any) string {
	m, ok := b.(map[string]any)
	if !ok {
		return ""
	}
	s, _ := m["type"].(string)
	return s
}

func blockID(b any, key string) string {
	m, ok := b.(map[string]any)
	if !ok {
		return ""
	}
	s, _ := m[key].(string)
	return s
}

func asBlockList(content any) []any {
	switch t := content.(type) {
	case []any:
		return t
	case []map[string]any:
		out := make([]any, len(t))
		for i, b := range t {
			out[i] = b
		}
		return out
	default:
		return nil
	}
}

func convertSystem(content string) any {
	if strings.TrimSpace(content) == "" {
		return nil
	}
	return content
}

func convertAssistant(m chatcompletions.Message) wireMessage {
	var blocks []any
	if s := strings.TrimSpace(m.Content); s != "" {
		blocks = append(blocks, textBlock(m.Content))
	}
	for _, tc := range m.ToolCalls {
		name := tc.Function.Name
		blocks = append(blocks, map[string]any{
			"type":  "tool_use",
			"id":    SanitizeToolID(tc.ID),
			"name":  name,
			"input": parseToolArgs(tc.Function.Arguments),
		})
	}
	if len(blocks) == 0 {
		blocks = []any{textBlock(emptyTextPlaceholder)}
	}
	return wireMessage{Role: "assistant", Content: blocks}
}

func appendToolResult(result *[]wireMessage, m chatcompletions.Message) {
	var content any = m.Content
	if len(m.Images) > 0 {
		blocks := []any{}
		if m.Content != "" {
			blocks = append(blocks, textBlock(m.Content))
		}
		for _, img := range m.Images {
			blocks = append(blocks, map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": img.MIME, "data": img.Base64}})
		}
		content = blocks
	} else if content == "" {
		content = "(no output)"
	}
	tr := map[string]any{
		"type":        "tool_result",
		"tool_use_id": SanitizeToolID(m.ToolCallID),
		"content":     content,
	}
	if len(*result) > 0 {
		last := &(*result)[len(*result)-1]
		if last.Role == "user" {
			if list := asBlockList(last.Content); len(list) > 0 && blockType(list[0]) == "tool_result" {
				last.Content = append(list, tr)
				return
			}
		}
	}
	*result = append(*result, wireMessage{Role: "user", Content: []any{tr}})
}

func convertUser(content string) wireMessage {
	if strings.TrimSpace(content) == "" {
		content = emptyMessage
	}
	return wireMessage{Role: "user", Content: content}
}

func stripOrphanedToolBlocks(result []wireMessage) {
	for i := range result {
		if result[i].Role != "assistant" {
			continue
		}
		list := asBlockList(result[i].Content)
		if list == nil {
			continue
		}
		useIDs := map[string]bool{}
		for _, b := range list {
			if blockType(b) == "tool_use" {
				useIDs[blockID(b, "id")] = true
			}
		}
		if len(useIDs) == 0 {
			continue
		}
		adj := map[string]bool{}
		if i+1 < len(result) && result[i+1].Role == "user" {
			for _, b := range asBlockList(result[i+1].Content) {
				if blockType(b) == "tool_result" {
					adj[blockID(b, "tool_use_id")] = true
				}
			}
		}
		var kept []any
		for _, b := range list {
			if blockType(b) == "tool_use" && !adj[blockID(b, "id")] {
				continue
			}
			kept = append(kept, b)
		}
		if len(kept) == 0 {
			kept = []any{textBlock("(tool call removed)")}
		}
		result[i].Content = kept
	}
	surviving := map[string]bool{}
	for _, m := range result {
		if m.Role != "assistant" {
			continue
		}
		for _, b := range asBlockList(m.Content) {
			if blockType(b) == "tool_use" {
				surviving[blockID(b, "id")] = true
			}
		}
	}
	for i := range result {
		if result[i].Role != "user" {
			continue
		}
		list := asBlockList(result[i].Content)
		if list == nil {
			continue
		}
		var kept []any
		changed := false
		for _, b := range list {
			if blockType(b) == "tool_result" && !surviving[blockID(b, "tool_use_id")] {
				changed = true
				continue
			}
			kept = append(kept, b)
		}
		if !changed {
			continue
		}
		if len(kept) == 0 {
			kept = []any{textBlock("(tool result removed)")}
		}
		result[i].Content = kept
	}
}

func mergeConsecutiveRoles(result []wireMessage) []wireMessage {
	var fixed []wireMessage
	for _, m := range result {
		if len(fixed) == 0 || fixed[len(fixed)-1].Role != m.Role {
			fixed = append(fixed, m)
			continue
		}
		fixed[len(fixed)-1].Content = concatContent(fixed[len(fixed)-1].Content, m.Content)
	}
	return fixed
}

func ensureLeadingUser(result *[]wireMessage) {
	if len(*result) > 0 && (*result)[0].Role != "user" {
		*result = append([]wireMessage{{Role: "user", Content: []any{textBlock(emptyTextPlaceholder)}}}, *result...)
	}
}

// ConvertMessages is official convert_messages_to_anthropic for the oneshot
// text / tool_use / tool_result subset (no thinking signatures or cache).
func ConvertMessages(msgs []chatcompletions.Message) (system any, out []wireMessage) {
	for _, m := range msgs {
		switch m.Role {
		case "system":
			system = convertSystem(m.Content)
		case "assistant":
			out = append(out, convertAssistant(m))
		case "tool":
			appendToolResult(&out, m)
		default:
			if len(m.Images) == 0 {
				out = append(out, convertUser(m.Content))
				continue
			}
			blocks := []any{}
			if m.Content != "" {
				blocks = append(blocks, textBlock(m.Content))
			}
			for _, img := range m.Images {
				blocks = append(blocks, map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": img.MIME, "data": img.Base64}})
			}
			out = append(out, wireMessage{Role: "user", Content: blocks})
		}
	}
	stripOrphanedToolBlocks(out)
	out = mergeConsecutiveRoles(out)
	ensureLeadingUser(&out)
	return system, out
}
