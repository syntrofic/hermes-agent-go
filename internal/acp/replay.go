package acp

import (
	"encoding/json"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

// Official persistence.conversation.messages typography.
const (
	contentRefusedDisplayKind = "content_refused"
	contentRefusedMetadataKey = "content_refused"
	contentRefusedNotice      = "This message was refused by the model's safety filter — try a different query."
	handoffMarkerPrefix       = "[CONTEXT COMPACTION — REFERENCE ONLY]"
	mergedSummaryDelimiter    = "[END OF PRIOR CONTEXT — COMPACTION SUMMARY BELOW]"
)

var toolKindMap = map[string]string{
	"read_file": "read", "skill_view": "read", "skills_list": "read",
	"browser_snapshot": "read", "browser_vision": "read", "browser_get_images": "read",
	"vision_analyze": "read",
	"write_file":     "edit", "patch": "edit", "skill_manage": "edit",
	"search_files": "search",
	"terminal":     "execute", "process": "execute", "execute_code": "execute",
	"browser_click": "execute", "browser_type": "execute", "browser_scroll": "execute",
	"browser_press": "execute", "browser_back": "execute", "delegate_task": "execute",
	"image_generate": "execute", "text_to_speech": "execute",
	"web_search": "fetch", "web_extract": "fetch", "browser_navigate": "fetch",
	"todo":      "other",
	"_thinking": "think",
}

type sessionUpdateEvent struct {
	SessionUpdate string         `json:"sessionUpdate"`
	Content       any            `json:"content,omitempty"`
	Meta          map[string]any `json:"_meta,omitempty"`
	ToolCallID    string         `json:"toolCallId,omitempty"`
	Title         string         `json:"title,omitempty"`
	Kind          string         `json:"kind,omitempty"`
	Status        string         `json:"status,omitempty"`
	RawInput      any            `json:"rawInput,omitempty"`
	RawOutput     any            `json:"rawOutput,omitempty"`
}

type textBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type sessionUpdateParams struct {
	SessionID string             `json:"sessionId"`
	Update    sessionUpdateEvent `json:"update"`
}

func replayHistory(msgs []store.Message) []sessionUpdateEvent {
	// Official _history_replay_updates: user/assistant text (compaction _meta),
	// content_refused ask+notice, assistant thoughts, tool_call start/complete.
	var out []sessionUpdateEvent
	active := map[string]toolCall{}
	for _, m := range msgs {
		switch strings.TrimSpace(m.Role) {
		case "user":
			out = append(out, userHistoryUpdates(m)...)
		case "assistant":
			if thought := historyReasoningText(m); thought != "" {
				out = append(out, sessionUpdateEvent{
					SessionUpdate: "agent_thought_chunk",
					Content:       textBlock{Type: "text", Text: thought},
				})
			}
			if ev, ok := historyMessageChunk("assistant", m); ok {
				out = append(out, ev)
			}
			for _, tc := range parseToolCalls(m.ToolCalls) {
				if tc.id == "" {
					continue
				}
				active[tc.id] = tc
				out = append(out, toolStart(tc))
			}
		case "tool":
			id := strings.TrimSpace(m.ToolCallID)
			name := strings.TrimSpace(m.ToolName)
			var args map[string]any
			if prior, ok := active[id]; ok {
				name = prior.name
				args = prior.args
				delete(active, id)
			}
			if id == "" || name == "" {
				continue
			}
			out = append(out, toolComplete(id, name, m.Content, args))
		}
	}
	return out
}

func userHistoryUpdates(m store.Message) []sessionUpdateEvent {
	if notice, ok := refusedNotice(m); ok {
		var out []sessionUpdateEvent
		if text := flattenHistoryText(m.Content); text != "" {
			out = append(out, sessionUpdateEvent{
				SessionUpdate: "user_message_chunk",
				Content:       textBlock{Type: "text", Text: text},
				Meta:          map[string]any{"hermes": map[string]any{"contentRefused": true}},
			})
		}
		out = append(out, sessionUpdateEvent{
			SessionUpdate: "agent_message_chunk",
			Content:       textBlock{Type: "text", Text: notice},
		})
		return out
	}
	if ev, ok := historyMessageChunk("user", m); ok {
		return []sessionUpdateEvent{ev}
	}
	return nil
}

func historyMessageChunk(role string, m store.Message) (sessionUpdateEvent, bool) {
	text := flattenHistoryText(m.Content)
	if text == "" {
		return sessionUpdateEvent{}, false
	}
	tag := "user_message_chunk"
	if role == "assistant" {
		tag = "agent_message_chunk"
	}
	ev := sessionUpdateEvent{SessionUpdate: tag, Content: textBlock{Type: "text", Text: text}}
	if meta := historySummaryMeta(m, text); meta != nil {
		ev.Meta = meta
	}
	return ev, true
}

func historySummaryMeta(m store.Message, text string) map[string]any {
	kind := classifySummaryContent(text)
	if kind == "" && m.CompressedSummary {
		kind = "standalone"
	}
	switch kind {
	case "standalone":
		return map[string]any{"hermes": map[string]any{"compactionSummary": true}}
	case "merged":
		return map[string]any{"hermes": map[string]any{"containsCompactionSummary": true}}
	default:
		return nil
	}
}

func classifySummaryContent(text string) string {
	text = strings.TrimLeft(text, " \t\r\n")
	if i := strings.Index(text, mergedSummaryDelimiter); i >= 0 {
		after := strings.TrimLeft(text[i+len(mergedSummaryDelimiter):], " \t\r\n")
		if strings.HasPrefix(after, handoffMarkerPrefix) {
			return "merged"
		}
		return ""
	}
	if strings.HasPrefix(text, handoffMarkerPrefix) {
		return "standalone"
	}
	return ""
}

func refusedNotice(m store.Message) (string, bool) {
	if m.DisplayKind != contentRefusedDisplayKind {
		return "", false
	}
	meta := map[string]any{}
	if m.DisplayMetadata != "" {
		_ = json.Unmarshal([]byte(m.DisplayMetadata), &meta)
	}
	entry, _ := meta[contentRefusedMetadataKey].(map[string]any)
	if notice, _ := entry["notice"].(string); strings.TrimSpace(notice) != "" {
		return notice, true
	}
	return contentRefusedNotice, true
}

func flattenHistoryText(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "[") {
		var parts []any
		if json.Unmarshal([]byte(trimmed), &parts) == nil {
			var texts []string
			for _, item := range parts {
				switch v := item.(type) {
				case string:
					if s := strings.TrimSpace(v); s != "" {
						texts = append(texts, s)
					}
				case map[string]any:
					if s, _ := v["text"].(string); strings.TrimSpace(s) != "" {
						texts = append(texts, strings.TrimSpace(s))
					} else if typ, _ := v["type"].(string); typ == "text" {
						if s, _ := v["content"].(string); strings.TrimSpace(s) != "" {
							texts = append(texts, strings.TrimSpace(s))
						}
					}
				}
			}
			return strings.Join(texts, "\n")
		}
	}
	return trimmed
}

func historyReasoningText(m store.Message) string {
	if s := flattenHistoryText(m.ReasoningContent); s != "" {
		return s
	}
	return flattenHistoryText(m.Reasoning)
}

type toolCall struct {
	id   string
	name string
	args map[string]any
}

func parseToolCalls(raw string) []toolCall {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var items []map[string]any
	if json.Unmarshal([]byte(raw), &items) != nil {
		return nil
	}
	var out []toolCall
	for _, item := range items {
		if item == nil {
			continue
		}
		id := firstString(item, "id", "call_id", "tool_call_id")
		name, args := toolNameArgs(item)
		if id == "" {
			continue
		}
		out = append(out, toolCall{id: id, name: name, args: args})
	}
	return out
}

func toolNameArgs(item map[string]any) (string, map[string]any) {
	fn, _ := item["function"].(map[string]any)
	name := firstString(fn, "name")
	if name == "" {
		name = firstString(item, "name")
	}
	if name == "" {
		name = "unknown_tool"
	}
	raw := any(nil)
	if fn != nil && fn["arguments"] != nil {
		raw = fn["arguments"]
	} else if item["arguments"] != nil {
		raw = item["arguments"]
	} else if item["args"] != nil {
		raw = item["args"]
	}
	return name, coerceToolArgs(raw)
}

func coerceToolArgs(raw any) map[string]any {
	switch v := raw.(type) {
	case map[string]any:
		return v
	case string:
		var m map[string]any
		if json.Unmarshal([]byte(v), &m) == nil {
			return m
		}
	}
	return map[string]any{}
}

func firstString(m map[string]any, keys ...string) string {
	if m == nil {
		return ""
	}
	for _, k := range keys {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func toolKind(name string) string {
	if k, ok := toolKindMap[name]; ok {
		return k
	}
	return "other"
}

func toolStart(tc toolCall) sessionUpdateEvent {
	ev := sessionUpdateEvent{
		SessionUpdate: "tool_call",
		ToolCallID:    tc.id,
		Title:         tc.name, // official title is name when the preview is empty
		Kind:          toolKind(tc.name),
	}
	if len(tc.args) > 0 {
		// Official unknown-tool path: echo arguments as content and raw_input.
		blob, _ := json.Marshal(tc.args)
		ev.Content = []any{
			map[string]any{"type": "content", "content": textBlock{Type: "text", Text: string(blob)}},
		}
		ev.RawInput = tc.args
	}
	return ev
}

func toolComplete(id, name, result string, args map[string]any) sessionUpdateEvent {
	_ = args
	ev := sessionUpdateEvent{
		SessionUpdate: "tool_call_update",
		ToolCallID:    id,
		Kind:          toolKind(name),
		Status:        "completed",
	}
	if strings.TrimSpace(result) != "" {
		// Official raw_output is omitted for polished tools or structured JSON;
		// fixture tools are unpolished string results, so the string is included.
		if !jsonLooksStructured(result) && !isPolishedTool(name) {
			ev.RawOutput = result
		}
	}
	return ev
}

func jsonLooksStructured(s string) bool {
	var v any
	if json.Unmarshal([]byte(s), &v) != nil {
		return false
	}
	switch v.(type) {
	case map[string]any, []any:
		return true
	default:
		return false
	}
}

func isPolishedTool(name string) bool {
	switch name {
	case "todo", "memory", "session_search", "delegate_task",
		"read_file", "write_file", "patch", "search_files", "terminal", "process", "execute_code",
		"skill_view", "skills_list", "skill_manage", "web_search", "web_extract",
		"browser_navigate", "browser_click", "browser_type", "browser_press", "browser_scroll",
		"browser_back", "browser_snapshot", "browser_console", "browser_get_images", "browser_vision",
		"vision_analyze", "image_generate", "text_to_speech",
		"cronjob", "send_message", "clarify", "discord", "discord_admin",
		"kanban_create", "kanban_show", "kanban_comment", "kanban_complete",
		"kanban_block", "kanban_request_review", "kanban_request_changes",
		"kanban_link", "kanban_heartbeat":
		return true
	default:
		return false
	}
}
