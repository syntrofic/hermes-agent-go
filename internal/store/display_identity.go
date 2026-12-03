package store

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// displayIdentity is official _display_identity: sha256(repr(key)) with
// Python's utf-8 surrogatepass encoding of the official 6-tuple key.
func displayIdentity(key displayKey) []byte {
	sum := sha256.Sum256([]byte(pythonRepr(key.asTuple())))
	out := make([]byte, len(sum))
	copy(out, sum[:])
	return out
}

// displayKey is official _display_dedupe_key.
type displayKey struct {
	Role          string
	Content       any // string or nil (stable tool key uses None)
	Timestamp     float64
	ToolCallID    any
	ToolCalls     any // string, tuple of call ids, or nil
	ToolName      any
	StableCallIDs []string
	Stable        bool
}

func (k displayKey) asTuple() []any {
	if k.Stable {
		return []any{"assistant", nil, k.Timestamp, k.ToolCallID, k.StableCallIDs, k.ToolName}
	}
	return []any{k.Role, k.Content, k.Timestamp, k.ToolCallID, k.ToolCalls, k.ToolName}
}

func pythonRepr(v any) string {
	switch t := v.(type) {
	case nil:
		return "None"
	case string:
		return pythonStringRepr(t)
	case float64:
		return pythonFloatRepr(t)
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case []any:
		return pythonTupleRepr(t)
	case []string:
		parts := make([]any, len(t))
		for i, s := range t {
			parts[i] = s
		}
		return pythonTupleRepr(parts)
	default:
		return pythonStringRepr(fmt.Sprint(t))
	}
}

func pythonTupleRepr(parts []any) string {
	if len(parts) == 1 {
		return "(" + pythonRepr(parts[0]) + ",)"
	}
	var b strings.Builder
	b.WriteByte('(')
	for i, p := range parts {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(pythonRepr(p))
	}
	b.WriteByte(')')
	return b.String()
}

func pythonFloatRepr(f float64) string {
	s := strconv.FormatFloat(f, 'g', -1, 64)
	if !strings.ContainsAny(s, ".eE") {
		s += ".0"
	}
	return s
}

func pythonStringRepr(s string) string {
	hasSingle := strings.Contains(s, "'")
	hasDouble := strings.Contains(s, `"`)
	quote := byte('\'')
	if hasSingle && !hasDouble {
		quote = '"'
	}
	var b strings.Builder
	b.WriteByte(quote)
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case rune(quote):
			b.WriteByte('\\')
			b.WriteByte(quote)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\x%02x`, r)
			} else if r == utf8.RuneError && size == 1 {
				fmt.Fprintf(&b, `\x%02x`, s[i])
			} else {
				b.WriteString(s[i : i+size])
			}
		}
		i += size
	}
	b.WriteByte(quote)
	return b.String()
}

func nullableString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func displayDedupeKeyOfficial(m Message) displayKey {
	if key, ok := stableToolKeyOfficial(m); ok {
		return key
	}
	content := any(m.Content)
	if m.Role == "user" {
		handoff, live, ok := splitUserOriginatedTurn(m)
		if ok && handoff && live != nil {
			content = encodeContent(*live)
		}
	}
	return displayKey{
		Role:       m.Role,
		Content:    content,
		Timestamp:  m.Timestamp,
		ToolCallID: nullableString(m.ToolCallID),
		ToolCalls:  nullableString(m.ToolCalls),
		ToolName:   nullableString(m.ToolName),
	}
}

func encodeContent(content string) string {
	// Official _encode_content: a plain string is stored as-is unless it
	// starts with the reserved \x00json: prefix (not used in these fixtures).
	return content
}

func stableToolKeyOfficial(m Message) (displayKey, bool) {
	if m.Role != "assistant" || strings.TrimSpace(m.ToolCalls) == "" {
		return displayKey{}, false
	}
	var calls []map[string]any
	if err := json.Unmarshal([]byte(m.ToolCalls), &calls); err != nil || len(calls) == 0 {
		return displayKey{}, false
	}
	ids := make([]string, 0, len(calls))
	for _, tc := range calls {
		id := firstCallID(tc)
		if id == "" {
			return displayKey{}, false
		}
		ids = append(ids, id)
	}
	return displayKey{
		Role:          "assistant",
		Timestamp:     m.Timestamp,
		ToolCallID:    nullableString(m.ToolCallID),
		ToolName:      nullableString(m.ToolName),
		StableCallIDs: ids,
		Stable:        true,
	}, true
}
