package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/google/uuid"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
)

// ErrTraceRedaction is deliberately free of message text or raw exceptions.
var ErrTraceRedaction = errors.New("Redaction failed; refusing to export unredacted trace content.")

// BuildTraceJSONL converts the active conversation into the Claude Code event
// stream consumed by the HF trace viewer. The CLI supplies cwd="" upstream:
// gitBranch stays empty and cwd falls back to the invoking directory.
func BuildTraceJSONL(messages []*pyval.Map, id, model string, scrub bool) (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	t := traceEncoder{now: time.Now(), cwd: cwd, newID: uuid.NewString}
	if scrub {
		t.redact = redact.Force
	}
	return t.encode(messages, id, model)
}

type traceEncoder struct {
	now    time.Time
	cwd    string
	newID  func() string
	redact func(string) string
}

func traceObject(pairs ...any) *pyval.Map {
	m := pyval.NewMap()
	for i := 0; i < len(pairs); i += 2 {
		m.Set(pairs[i].(string), pairs[i+1])
	}
	return m
}

func (t traceEncoder) encode(messages []*pyval.Map, id, model string) (result string, err error) {
	// A failed redactor must never leak a partial stream to stdout or an upload.
	if t.redact != nil {
		defer func() {
			if recover() != nil {
				result = ""
				err = ErrTraceRedaction
			}
		}()
	}
	var out strings.Builder
	var parent any
	stamp := t.now.UTC().Format("2006-01-02T15:04:05.000Z")
	if model == "" {
		model = "unknown"
	}
	for _, m := range messages {
		if m.M["role"] == "system" {
			continue
		}
		turn := t.newID()
		msg := t.message(m, model)
		entry := traceObject("parentUuid", parent, "isSidechain", false, "userType", "external", "cwd", t.cwd,
			"sessionId", id, "version", "hermes-agent", "gitBranch", "", "uuid", turn, "timestamp", stamp,
			"type", msg.M["role"], "message", msg)
		out.WriteString(pyval.JSONDumps(entry))
		out.WriteByte('\n')
		parent = turn
	}
	return out.String(), nil
}

func (t traceEncoder) message(m *pyval.Map, model string) *pyval.Map {
	content := m.M["content"]
	switch m.M["role"] {
	case "assistant":
		blocks := t.contentBlocks(content)
		calls, _ := m.M["tool_calls"].([]any)
		for _, item := range calls {
			call, ok := item.(*pyval.Map)
			if !ok {
				continue
			}
			fn, _ := call.M["function"].(*pyval.Map)
			if fn == nil {
				fn = pyval.NewMap()
			}
			input := parseTraceArgs(fn.M["arguments"])
			if t.redact != nil {
				input = t.redactStructured(input)
			}
			id := exportText(call.M["id"], "")
			if id == "" {
				id = "toolu_" + strings.ReplaceAll(t.newID(), "-", "")[:16]
			}
			name := exportText(fn.M["name"], exportText(call.M["name"], "tool"))
			blocks = append(blocks, traceObject("type", "tool_use", "id", id, "name", name, "input", input))
		}
		if len(blocks) == 0 {
			blocks = append(blocks, t.textBlock(""))
		}
		return traceObject("role", "assistant", "model", model, "content", blocks)
	case "tool":
		callID := exportText(m.M["tool_call_id"], exportText(m.M["tool_name"], "tool"))
		body, ok := content.(string)
		if !ok {
			body = traceASCIIJSON(content)
		}
		content = []any{traceObject("type", "tool_result", "tool_use_id", callID, "content", t.scrub(body))}
	default:
		if _, ok := content.(string); ok {
			content = t.scrub(content)
		} else {
			content = t.contentBlocks(content)
		}
	}
	return traceObject("role", "user", "content", content)
}

func (t traceEncoder) scrub(value any) any {
	if s, ok := value.(string); ok && s != "" && t.redact != nil {
		return t.redact(s)
	}
	return value
}

func (t traceEncoder) textBlock(text any) *pyval.Map {
	return traceObject("type", "text", "text", t.scrub(text))
}

func (t traceEncoder) contentBlocks(content any) []any {
	blocks := []any{}
	switch v := content.(type) {
	case nil:
	case string:
		blocks = append(blocks, t.textBlock(v))
	case []any:
		for _, item := range v {
			p, ok := item.(*pyval.Map)
			if !ok {
				blocks = append(blocks, t.textBlock(pyval.Str(item)))
				continue
			}
			switch p.M["type"] {
			case "text":
				text, ok := p.Get("text")
				if !ok {
					text = ""
				}
				blocks = append(blocks, t.textBlock(text))
			case "image_url", "image":
				blocks = append(blocks, traceObject("type", "text", "text", "[image omitted]"))
			default:
				blocks = append(blocks, t.textBlock(traceASCIIJSON(p)))
			}
		}
	default:
		blocks = append(blocks, t.textBlock(traceASCIIJSON(v)))
	}
	return blocks
}

// Non-text parts and non-string tool results use json.dumps' default
// ensure_ascii=True inside the otherwise UTF-8 JSONL envelope.
func traceASCIIJSON(v any) string {
	var b strings.Builder
	for _, r := range pyval.JSONDumps(v) {
		switch {
		case r < 127:
			b.WriteRune(r)
		case r <= 0xffff:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			hi, lo := utf16.EncodeRune(r)
			fmt.Fprintf(&b, `\u%04x\u%04x`, hi, lo)
		}
	}
	return b.String()
}

func parseTraceArgs(raw any) any {
	switch v := raw.(type) {
	case *pyval.Map:
		return v
	case string:
		if strings.TrimSpace(v) == "" {
			break
		}
		if json.Valid([]byte(v)) {
			if parsed, err := pyval.FromJSON([]byte(v)); err == nil {
				return parsed
			}
		}
		return traceObject("_raw", v)
	}
	return pyval.NewMap()
}

// redactStructured mirrors agent.redact_structured. Redact quoted leaves
// in their key context, then require the serialized tree to be a fixed point.
// Hard masking and a shape-preserving sentinel are the last two fallbacks.
func (t traceEncoder) redactStructured(value any) any {
	for _, hard := range []bool{false, true} {
		out := t.walk(value, "", hard)
		payload := pyval.JSONDumps(out)
		if t.redact(payload) == payload {
			return out
		}
	}
	const sentinel = "[redaction-unverified]"
	switch value.(type) {
	case *pyval.Map:
		return traceObject("_redaction", sentinel)
	case []any:
		return []any{sentinel}
	default:
		return sentinel
	}
}

func (t traceEncoder) walk(value any, prefix string, hard bool) any {
	switch v := value.(type) {
	case *pyval.Map:
		out := pyval.NewMap()
		for _, key := range v.Keys {
			masked := t.redactLeaf(key, "")
			out.Set(masked, t.walk(v.M[key], pyval.JSONDumps(masked)+": ", hard))
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = t.walk(item, "", hard)
		}
		return out
	case string:
		if hard {
			return "***"
		}
		return t.redactLeaf(v, prefix)
	}
	return value
}

func (t traceEncoder) redactLeaf(value, prefix string) string {
	s := prefix + pyval.JSONDumps(value)
	for range 4 {
		next := t.redact(s)
		if next == s {
			break
		}
		s = next
	}
	tail, ok := strings.CutPrefix(s, prefix)
	if ok && json.Valid([]byte(tail)) {
		var v any
		if json.Unmarshal([]byte(tail), &v) == nil {
			if str, ok := v.(string); ok {
				return str
			}
		}
	}
	return "***"
}
