package gemininative

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

// Official DEFAULT_GEMINI_BASE_URL and the published native output ceiling.
const (
	DefaultBaseURL         = "https://generativelanguage.googleapis.com/v1beta"
	DefaultMaxOutputTokens = 65535
	SkipThoughtSignature   = "skip_thought_signature_validator"
	InterruptedPlaceholder = "[The previous response was interrupted before it completed.]"
	MissingKeyError        = "Gemini native client requires an API key, but none was provided. Set GOOGLE_API_KEY or GEMINI_API_KEY in your environment / ~/.hermes/.env (get one at https://aistudio.google.com/app/apikey), or run `hermes setup` to configure the Google provider."
)

var apiVersionSegment = regexp.MustCompile(`(?i)^v\d+(?:alpha|beta)?\d*$`)

// BareModelID is official bare_gemini_model_id: strip google/ or gemini/ for the URL id.
func BareModelID(model string) string {
	name := strings.TrimSpace(model)
	lower := strings.ToLower(name)
	for _, prefix := range []string{"google/", "gemini/"} {
		if strings.HasPrefix(lower, prefix) {
			rest := strings.TrimSpace(name[len(prefix):])
			if rest != "" {
				return rest
			}
			return name
		}
	}
	return name
}

// GeminiVersion is official gemini_version: (major, minor), or (0, 0).
func GeminiVersion(model string) (int, int) {
	bare := strings.ToLower(BareModelID(model))
	re := regexp.MustCompile(`^gemini-(\d+)(?:\.(\d+))?`)
	m := re.FindStringSubmatch(bare)
	if m == nil {
		return 0, 0
	}
	major, _ := strconv.Atoi(m[1])
	minor := 0
	if m[2] != "" {
		minor, _ = strconv.Atoi(m[2])
	}
	return major, minor
}

// RequiresToolCallIDs is official gemini_requires_tool_call_ids (Gemini 3+).
func RequiresToolCallIDs(model string) bool {
	maj, _ := GeminiVersion(model)
	return maj >= 3
}

func geminiVersionAtLeast(model string, major, minor int) bool {
	maj, min := GeminiVersion(model)
	return maj > major || (maj == major && min >= minor)
}

// UsesThinkingLevel is official gemini_uses_thinking_level.
func UsesThinkingLevel(model string) bool {
	bare := strings.ToLower(BareModelID(model))
	if strings.HasPrefix(bare, "gemini-") && strings.HasSuffix(bare, "-latest") {
		return true
	}
	return geminiVersionAtLeast(bare, 3, 0)
}

// NormalizeBaseURL is official normalize_gemini_base_url.
func NormalizeBaseURL(baseURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(strings.ToLower(trimmed), "/openai") {
		trimmed = strings.TrimRight(trimmed[:len(trimmed)-len("/openai")], "/")
	}
	if trimmed == "" {
		trimmed = DefaultBaseURL
	}
	lower := strings.ToLower(trimmed)
	if strings.Contains(lower, "aiplatform.googleapis.com") && !strings.Contains(lower, "/endpoints/") {
		if strings.HasSuffix(lower, "/publishers/google") {
			return trimmed
		}
		last := trimmed[strings.LastIndex(trimmed, "/")+1:]
		if !strings.Contains(lower, "/projects/") && !apiVersionSegment.MatchString(last) {
			trimmed += "/v1beta1"
		}
		return trimmed + "/publishers/google"
	}
	last := trimmed[strings.LastIndex(trimmed, "/")+1:]
	if apiVersionSegment.MatchString(last) {
		return trimmed
	}
	return trimmed + "/v1beta"
}

// AcceptsParametersJSONSchema is official gemini_accepts_parameters_json_schema.
func AcceptsParametersJSONSchema(baseURL string) bool {
	return strings.HasSuffix(strings.TrimRight(strings.ToLower(strings.TrimSpace(baseURL)), "/"), "/v1beta")
}

// StreamEndpoint is official `{base}/models/{bare}:streamGenerateContent?alt=sse`.
func StreamEndpoint(baseURL, model string) string {
	base := NormalizeBaseURL(baseURL)
	return base + "/models/" + BareModelID(model) + ":streamGenerateContent?alt=sse"
}

// UnaryEndpoint is official `{base}/models/{bare}:generateContent`.
func UnaryEndpoint(baseURL, model string) string {
	base := NormalizeBaseURL(baseURL)
	return base + "/models/" + BareModelID(model) + ":generateContent"
}

func thinkingRequestsHeadroom(cfg map[string]any) bool {
	if len(cfg) == 0 {
		return false
	}
	if inc, ok := cfg["includeThoughts"].(bool); ok && !inc {
		return false
	}
	if budget, ok := cfg["thinkingBudget"].(int); ok && budget <= 0 {
		if _, has := cfg["thinkingLevel"]; !has {
			return false
		}
	}
	return true
}

// EffectiveMaxOutputTokens is official effective_gemini_max_output_tokens.
func EffectiveMaxOutputTokens(maxTokens int, thinking map[string]any) int {
	requested := maxTokens
	if requested <= 0 || thinkingRequestsHeadroom(thinking) {
		if requested > DefaultMaxOutputTokens {
			return requested
		}
		return DefaultMaxOutputTokens
	}
	return requested
}

var highEfforts = map[string]bool{"high": true, "xhigh": true, "max": true, "ultra": true}

// BuildThinkingConfig is official build_gemini_thinking_config (oneshot subset).
func BuildThinkingConfig(model, effort string) map[string]any {
	bare := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(model), "google/"))
	if !strings.HasPrefix(bare, "gemini") {
		return nil
	}
	effort = strings.ToLower(strings.TrimSpace(effort))
	if effort == "" {
		effort = "medium"
	}
	if strings.HasPrefix(bare, "gemini-4") {
		disabled := effort == "none"
		level := "medium"
		if disabled {
			level = "low"
		} else if highEfforts[effort] {
			level = "high"
		} else if effort == "low" || effort == "minimal" {
			level = "low"
		}
		return map[string]any{"includeThoughts": !disabled, "thinkingLevel": level}
	}
	if effort == "none" {
		cfg := map[string]any{"includeThoughts": false}
		if strings.HasPrefix(bare, "gemini-2.5-") {
			cfg["thinkingBudget"] = 0
		} else if UsesThinkingLevel(bare) {
			cfg["thinkingLevel"] = "low"
		}
		return cfg
	}
	cfg := map[string]any{"includeThoughts": true}
	if strings.HasPrefix(bare, "gemini-2.5-") {
		return cfg
	}
	if effort != "minimal" && effort != "low" && effort != "medium" && !highEfforts[effort] {
		effort = "medium"
	}
	if UsesThinkingLevel(bare) {
		if strings.Contains(bare, "pro") {
			if highEfforts[effort] {
				cfg["thinkingLevel"] = "high"
			} else {
				cfg["thinkingLevel"] = "low"
			}
		} else if effort == "minimal" || effort == "low" {
			cfg["thinkingLevel"] = "low"
		} else if highEfforts[effort] {
			cfg["thinkingLevel"] = "high"
		} else {
			cfg["thinkingLevel"] = "medium"
		}
	}
	return cfg
}

func coerceText(content any) string {
	switch v := content.(type) {
	case nil:
		return ""
	case string:
		return v
	case []any:
		var parts []string
		for _, item := range v {
			if s, ok := item.(string); ok {
				parts = append(parts, s)
				continue
			}
			if m, ok := item.(map[string]any); ok && m["type"] == "text" {
				if t, ok := m["text"].(string); ok {
					parts = append(parts, t)
				}
			}
		}
		return strings.Join(parts, "\n")
	default:
		return ""
	}
}

func looksLikeJSONSchema(node any) bool {
	switch n := node.(type) {
	case map[string]any:
		for k, v := range n {
			if k == "$ref" {
				if s, ok := v.(string); ok && strings.HasPrefix(s, "#/") {
					return true
				}
			}
			if looksLikeJSONSchema(v) {
				return true
			}
		}
	case []any:
		for _, item := range n {
			if looksLikeJSONSchema(item) {
				return true
			}
		}
	}
	return false
}

func toolCallID(tc map[string]any) string {
	if s, ok := tc["id"].(string); ok && s != "" {
		return s
	}
	if s, ok := tc["call_id"].(string); ok && s != "" {
		return s
	}
	return ""
}

func translateToolCall(tc map[string]any, includeIDs bool) map[string]any {
	fn, _ := tc["function"].(map[string]any)
	if fn == nil {
		fn = map[string]any{}
	}
	argsRaw, _ := fn["arguments"].(string)
	var args any
	if strings.TrimSpace(argsRaw) != "" {
		if err := json.Unmarshal([]byte(argsRaw), &args); err != nil {
			args = map[string]any{"_raw": argsRaw}
		}
	} else {
		args = map[string]any{}
	}
	if _, ok := args.(map[string]any); !ok {
		args = map[string]any{"_value": args}
	}
	name, _ := fn["name"].(string)
	call := map[string]any{"name": name, "args": args}
	if includeIDs {
		if id := toolCallID(tc); id != "" {
			call["id"] = id
		}
	}
	return map[string]any{"functionCall": call, "thoughtSignature": SkipThoughtSignature}
}

func translateToolResult(msg map[string]any, names map[string]string, includeIDs bool) map[string]any {
	id, _ := msg["tool_call_id"].(string)
	name := names[id]
	if name == "" {
		if n, ok := msg["name"].(string); ok && n != "" {
			name = n
		} else if id != "" {
			name = id
		} else {
			name = "tool"
		}
	}
	content := coerceText(msg["content"])
	var parsed any
	trimmed := strings.TrimSpace(content)
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal([]byte(content), &parsed); err != nil {
			parsed = nil
		}
	}
	resp := any(map[string]any{"output": content})
	if m, ok := parsed.(map[string]any); ok && !looksLikeJSONSchema(m) {
		resp = m
	}
	fr := map[string]any{"name": name, "response": resp}
	if includeIDs && id != "" {
		fr["id"] = id
	}
	return map[string]any{"functionResponse": fr}
}

func hasFunctionResponse(content map[string]any) bool {
	parts, _ := content["parts"].([]any)
	for _, p := range parts {
		pm, ok := p.(map[string]any)
		if ok {
			if _, ok := pm["functionResponse"]; ok {
				return true
			}
		}
	}
	return false
}

func mergeAlternating(contents []map[string]any) []map[string]any {
	var merged []map[string]any
	for _, content := range contents {
		same := false
		if len(merged) > 0 && merged[len(merged)-1]["role"] == content["role"] {
			same = true
		}
		if same && content["role"] == "user" && hasFunctionResponse(merged[len(merged)-1]) != hasFunctionResponse(content) {
			same = false
			merged = append(merged, map[string]any{
				"role":  "model",
				"parts": []any{map[string]any{"text": InterruptedPlaceholder}},
			})
		}
		if same {
			prev := merged[len(merged)-1]
			parts, _ := prev["parts"].([]any)
			more, _ := content["parts"].([]any)
			prev["parts"] = append(parts, more...)
		} else {
			merged = append(merged, content)
		}
	}
	return merged
}

// ConvertMessages returns official generateContent contents + systemInstruction.
func ConvertMessages(msgs []chatcompletions.Message, includeIDs bool) (contents []map[string]any, systemInstruction map[string]any) {
	var systemParts []string
	var out []map[string]any
	names := map[string]string{}
	for _, msg := range msgs {
		role := msg.Role
		if role == "" {
			role = "user"
		}
		if role == "system" {
			if t := coerceText(msg.Content); t != "" {
				systemParts = append(systemParts, t)
			}
			continue
		}
		if role == "tool" || role == "function" {
			m := map[string]any{"role": role, "content": msg.Content, "name": msg.Name, "tool_call_id": msg.ToolCallID}
			part := translateToolResult(m, names, includeIDs)
			if len(msg.Images) > 0 {
				parts := []any{part}
				for _, img := range msg.Images {
					parts = append(parts, map[string]any{"inlineData": map[string]any{"mimeType": img.MIME, "data": img.Base64}})
				}
				out = append(out, map[string]any{"role": "user", "parts": parts})
			} else {
				out = append(out, map[string]any{"role": "user", "parts": []any{part}})
			}
			continue
		}
		var parts []any
		if text := coerceText(msg.Content); text != "" {
			parts = append(parts, map[string]any{"text": text})
		}
		if role == "user" {
			for _, img := range msg.Images {
				parts = append(parts, map[string]any{"inlineData": map[string]any{"mimeType": img.MIME, "data": img.Base64}})
			}
		}
		for _, tc := range msg.ToolCalls {
			call := map[string]any{
				"id": tc.ID,
				"function": map[string]any{
					"name":      tc.Function.Name,
					"arguments": tc.Function.Arguments,
				},
			}
			if tc.ID != "" && tc.Function.Name != "" {
				names[tc.ID] = tc.Function.Name
			}
			parts = append(parts, translateToolCall(call, includeIDs))
		}
		if len(parts) == 0 {
			continue
		}
		gRole := "user"
		if role == "assistant" {
			gRole = "model"
		}
		out = append(out, map[string]any{"role": gRole, "parts": parts})
	}
	joined := strings.TrimSpace(strings.Join(systemParts, "\n"))
	if joined != "" {
		systemInstruction = map[string]any{"role": "system", "parts": []any{map[string]any{"text": joined}}}
	}
	return mergeAlternating(out), systemInstruction
}

var allowedSchemaKeys = map[string]bool{
	"type": true, "format": true, "title": true, "description": true, "nullable": true,
	"enum": true, "maxItems": true, "minItems": true, "properties": true, "required": true,
	"minProperties": true, "maxProperties": true, "minLength": true, "maxLength": true,
	"pattern": true, "example": true, "anyOf": true, "propertyOrdering": true, "default": true,
	"items": true, "minimum": true, "maximum": true,
}

func sanitizeSchema(schema any) map[string]any {
	m, ok := schema.(map[string]any)
	if !ok {
		return map[string]any{}
	}
	cleaned := map[string]any{}
	for k, v := range m {
		if !allowedSchemaKeys[k] {
			continue
		}
		switch k {
		case "properties":
			if props, ok := v.(map[string]any); ok {
				out := map[string]any{}
				for name, sub := range props {
					out[name] = sanitizeSchema(sub)
				}
				cleaned[k] = out
			}
		case "items":
			cleaned[k] = sanitizeSchema(v)
		case "anyOf":
			if list, ok := v.([]any); ok {
				var items []any
				for _, item := range list {
					items = append(items, sanitizeSchema(item))
				}
				cleaned[k] = items
			}
		default:
			cleaned[k] = v
		}
	}
	if req, ok := cleaned["required"].([]any); ok {
		propNames := map[string]bool{}
		if props, ok := cleaned["properties"].(map[string]any); ok {
			for name := range props {
				propNames[name] = true
			}
		}
		var valid []any
		for _, n := range req {
			if s, ok := n.(string); ok && propNames[s] {
				valid = append(valid, s)
			}
		}
		if len(valid) == 0 {
			delete(cleaned, "required")
		} else if len(valid) != len(req) {
			cleaned["required"] = valid
		}
	}
	return cleaned
}

func prepareJSONSchema(parameters any) map[string]any {
	m, ok := parameters.(map[string]any)
	if !ok || len(m) == 0 {
		return map[string]any{"type": "object", "properties": map[string]any{}}
	}
	// Shallow official prep: drop root $schema; $ref inlining is leftover when refs exist.
	out := map[string]any{}
	for k, v := range m {
		if k == "$schema" {
			continue
		}
		out[k] = v
	}
	if typ, _ := out["type"].(string); typ == "object" {
		if _, ok := out["properties"]; !ok {
			out["properties"] = map[string]any{}
		}
	}
	if len(out) == 0 {
		return map[string]any{"type": "object", "properties": map[string]any{}}
	}
	return out
}

// ConvertTools is official _translate_tools_to_gemini (oneshot OpenAI tools).
func ConvertTools(toolsList []tools.OpenAITool, jsonSchema bool) []map[string]any {
	var decls []map[string]any
	for _, t := range toolsList {
		fn := t.Function
		name, _ := fn["name"].(string)
		if strings.TrimSpace(name) == "" {
			continue
		}
		decl := map[string]any{"name": name}
		if d, ok := fn["description"].(string); ok && d != "" {
			decl["description"] = d
		}
		if params, ok := fn["parameters"]; ok {
			if jsonSchema {
				decl["parametersJsonSchema"] = prepareJSONSchema(params)
			} else {
				s := sanitizeSchema(params)
				if len(s) == 0 {
					s = map[string]any{"type": "object", "properties": map[string]any{}}
				}
				decl["parameters"] = s
			}
		}
		decls = append(decls, decl)
	}
	if len(decls) == 0 {
		return nil
	}
	return []map[string]any{{"functionDeclarations": decls}}
}

// BuildRequest is official build_gemini_request for the oneshot subset.
func BuildRequest(model, effort string, baseURL string, contents []map[string]any, system map[string]any, toolsList []tools.OpenAITool) map[string]any {
	thinking := BuildThinkingConfig(model, effort)
	gen := map[string]any{
		"maxOutputTokens": EffectiveMaxOutputTokens(0, thinking),
	}
	if thinking != nil {
		gen["thinkingConfig"] = thinking
	}
	req := map[string]any{"contents": contents, "generationConfig": gen}
	if system != nil {
		req["systemInstruction"] = system
	}
	if geminiTools := ConvertTools(toolsList, AcceptsParametersJSONSchema(NormalizeBaseURL(baseURL))); len(geminiTools) > 0 {
		req["tools"] = geminiTools
	}
	return req
}
