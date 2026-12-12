package store

import (
	"database/sql"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
)

// ExportTranscript uses the DISPLAY projection. A read-only export can't
// backfill display_order, so fold generations in memory. Include tombstones
// in the same SELECT so a rewound copy also hides its archived predecessors.
func (db *DB) ExportTranscript(id string, scrub bool) (*pyval.Map, error) {
	s, err := db.exportSessionRow(id, false)
	if err != nil || s == nil {
		return nil, err
	}
	messages, err := exportMessages(db.SQL, id, true)
	if err != nil {
		return nil, err
	}
	s.Set("messages", messages)
	if scrub {
		return redactExportValue(s).(*pyval.Map), nil
	}
	return s, nil
}

// Display identity is computed from the stored strings, before decoding
// multimodal content and tool calls into wire values.
func displayExportMessage(wire *pyval.Map, raw []any, order sql.NullInt64) Message {
	row := wire.M
	text := func(k string) string {
		v, _ := row[k].(string)
		return v
	}
	m := Message{
		ID: row["id"].(int64), SessionID: text("session_id"), Role: text("role"),
		ToolCallID: text("tool_call_id"), ToolName: text("tool_name"), DisplayKind: text("display_kind"),
		Reasoning: text("reasoning"), ReasoningContent: text("reasoning_content"),
		CompressedSummary: truthyInt(row["_compressed_summary"]), Active: truthyInt(row["active"]),
		Compacted: truthyInt(row["compacted"]), MessageUID: text("message_uid"), AbsorbedUIDs: text("absorbed_message_uids"),
		DisplayOrder: order.Int64, HasDisplayOrder: order.Valid,
	}
	m.Timestamp, _ = CoerceEpoch(row["timestamp"])
	for i, col := range messageWireKeys {
		switch col {
		case "content":
			m.Content = exportText(sqlToPy(raw[i]), "")
		case "tool_calls":
			m.ToolCalls = exportText(sqlToPy(raw[i]), "")
		case "display_metadata":
			m.DisplayMetadata = exportText(sqlToPy(raw[i]), "")
		}
	}
	return m
}

// redact_session_data scrubs keys as well as values, preserving colliding
// masked keys by appending #2, #3, ... rather than dropping a field.
func redactExportValue(value any) any {
	switch v := value.(type) {
	case string:
		return redact.Force(v)
	case *pyval.Map:
		out := pyval.NewMap()
		for _, key := range v.Keys {
			masked := redact.Force(key)
			unique := masked
			for n := 2; ; n++ {
				if _, ok := out.Get(unique); !ok {
					break
				}
				unique = fmt.Sprintf("%s#%d", masked, n)
			}
			out.Set(unique, redactExportValue(v.M[key]))
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, v := range v {
			out[i] = redactExportValue(v)
		}
		return out
	}
	return value
}

// SessionExportFilename matches hermes_cli.session_export.default_save_filename.
func SessionExportFilename(id, format string) string {
	safe := strings.Map(func(r rune) rune {
		if r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) {
			return r
		}
		return -1
	}, id)
	if safe == "" {
		safe = "session"
	}
	return "hermes_session_" + safe + "." + format
}

var (
	traceContext    = regexp.MustCompile(`(?is)<\s*memory-context\s*>.*?</\s*memory-context\s*>`)
	traceNote       = regexp.MustCompile(`(?i)\[System note:\s*The following is recalled memory context,\s*NOT new user input\.\s*Treat as (?:informational background data|authoritative reference data[^\]]*)\.\]\s*`)
	traceFence      = regexp.MustCompile(`(?i)</?\s*memory-context\s*>`)
	traceToolMarker = regexp.MustCompile(`^\[[A-Za-z_][A-Za-z0-9_.-]*\]$`)
)

// TraceConversation reads the active, insertion-ordered replay projection of
// one session. These are the fields consumed by agent.trace_upload.
func (db *DB) TraceConversation(id string) ([]*pyval.Map, string, error) {
	var model string
	err := db.SQL.QueryRow("SELECT COALESCE(model,'') FROM sessions WHERE id=?", id).Scan(&model)
	if err != nil && err != sql.ErrNoRows {
		return nil, "", err
	}
	rows, err := db.readTranscriptRows([]string{id}, DashboardMessagesOpts{Limit: -1})
	if err != nil {
		return nil, "", err
	}
	messages := make([]*pyval.Map, 0, len(rows))
	var previousHarness, skipAssistant bool
	for _, row := range rows {
		role, _ := row.M["role"].(string)
		if content, ok := row.M["content"].(string); ok {
			if role == "user" || role == "assistant" {
				for _, pattern := range []*regexp.Regexp{traceContext, traceNote, traceFence} {
					content = pattern.ReplaceAllString(content, "")
				}
				content = strings.TrimSpace(content)
				row.Set("content", content)
			}
			left := strings.TrimLeftFunc(content, unicode.IsSpace)
			if (role == "user" || role == "system") && (strings.HasPrefix(left, "Review the conversation above and update the skill library") ||
				strings.HasPrefix(left, "Review the conversation above and consider saving to memory")) {
				skipAssistant, previousHarness = !previousHarness, true
				continue
			}
			if calls, _ := row.M["tool_calls"].([]any); role == "assistant" && len(calls) > 0 && traceToolMarker.MatchString(content) {
				row.Set("content", "")
			}
		}
		skip := skipAssistant && role == "assistant"
		skipAssistant, previousHarness = false, false
		if !skip {
			messages = append(messages, row)
		}
	}
	return messages, model, nil
}
