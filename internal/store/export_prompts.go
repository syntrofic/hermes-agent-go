package store

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func promptTime(value any) any {
	if value == nil {
		return nil
	}
	raw := value
	if s, ok := value.(string); ok {
		if n, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil {
			value = n
		}
	}
	epoch, ok := CoerceEpoch(value)
	if !ok {
		return pyval.Str(raw)
	}
	return time.UnixMicro(int64(math.RoundToEven(epoch * 1e6))).UTC().Format("2006-01-02T15:04:05Z")
}

func promptText(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case []any:
		var lines []string
		for _, p := range v {
			if text := promptText(p); text != "" {
				lines = append(lines, text)
			}
		}
		return strings.Join(lines, "\n")
	case *pyval.Map:
		for _, key := range []string{"text", "content"} {
			if text, ok := v.M[key].(string); ok {
				return text
			}
		}
		return pyval.JSONDumps(sortedPromptKeys(v))
	}
	return pyval.Str(value)
}

func sortedPromptKeys(value any) any {
	switch v := value.(type) {
	case *pyval.Map:
		m := pyval.NewMap()
		for _, key := range v.Keys {
			m.Set(key, sortedPromptKeys(v.M[key]))
		}
		sort.Strings(m.Keys)
		return m
	case []any:
		out := make([]any, len(v))
		for i, p := range v {
			out[i] = sortedPromptKeys(p)
		}
		return out
	}
	return value
}

func promptHeading(s string) string {
	return strings.TrimSpace(strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ", "\u2028", " ", "\u2029", " ").Replace(s))
}

// RenderUserPrompts ports the --only user-prompts projection from
// hermes_cli.session_export. Prompt numbering restarts for each session.
func RenderUserPrompts(sessions []*pyval.Map, format string) (string, int) {
	var out strings.Builder
	md := format == "md"
	single := len(sessions) == 1
	marker := "##"
	if md && !single {
		marker = "###"
		out.WriteString("# User prompts export\n\n")
		if len(sessions) == 0 {
			out.WriteString("_No user prompts found._\n")
		}
	}
	count := 0
	for _, s := range sessions {
		id := pyval.Str(s.M["id"])
		if md {
			if single {
				fmt.Fprintf(&out, "# User prompts for session %s\n", promptHeading(id))
			} else {
				fmt.Fprintf(&out, "## Session %s\n", promptHeading(id))
			}
			fmt.Fprintf(&out, "- Session ID: `%s`\n", id)
			for _, field := range []struct{ key, label string }{{"source", "Source"}, {"model", "Model"}} {
				if val := exportText(s.M[field.key], ""); val != "" {
					fmt.Fprintf(&out, "- %s: `%s`\n", field.label, val)
				}
			}
			if title := exportText(s.M["title"], ""); title != "" {
				fmt.Fprintf(&out, "- Title: %s\n", promptHeading(title))
			}
			if ts := promptTime(s.M["started_at"]); ts != nil {
				fmt.Fprintf(&out, "- Started: %v\n", ts)
			}
			if n := s.M["message_count"]; n != nil {
				fmt.Fprintf(&out, "- Messages: %v\n", n)
			}
			out.WriteByte('\n')
		}
		index := 0
		msgs, _ := s.M["messages"].([]any)
		for _, raw := range msgs {
			m, ok := raw.(*pyval.Map)
			if !ok || m.M["role"] != "user" {
				continue
			}
			index++
			count++
			ts := promptTime(m.M["timestamp"])
			text := promptText(m.M["content"])
			if md {
				fmt.Fprintf(&out, "%s %d. %s\n", marker, index, exportText(ts, "timestamp unavailable"))
				if v := m.M["id"]; v != nil {
					fmt.Fprintf(&out, "Message ID: `%v`\n\n", v)
				}
				out.WriteString(text + "\n\n")
				continue
			}
			record := pyval.NewMap()
			record.Set("session_id", id)
			record.Set("index", int64(index))
			record.Set("created_at", ts)
			record.Set("role", "user")
			record.Set("text", text)
			if v := m.M["id"]; v != nil {
				record.Set("message_id", v)
			}
			if v := exportText(m.M["platform_message_id"], exportText(m.M["event_id"], "")); v != "" {
				record.Set("event_id", v)
			}
			out.WriteString(pyval.JSONDumps(record) + "\n")
		}
		if md && index == 0 {
			out.WriteString("_No user prompts found._\n\n")
		}
	}
	if md {
		return strings.TrimRight(out.String(), "\n") + "\n", count
	}
	return out.String(), count
}
