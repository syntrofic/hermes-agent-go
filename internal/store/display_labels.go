package store

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Official BRIDGE_TOOL_NAMES (tools.tool_labels).
var bridgeToolNames = map[string]bool{
	"tool_call":     true,
	"tool_search":   true,
	"tool_describe": true,
}

const (
	connectorEmoji    = "🔗"
	mcpEmoji          = "🔌"
	searchEmoji       = "🔎"
	describeEmoji     = "📖"
	defaultToolEmoji  = "⚡"
	mcpToolNamePrefix = "mcp__"
	connectorPrefix   = "connectors__"
)

var appTitles = map[string]string{
	"discord": "Discord", "figma": "Figma", "github": "GitHub", "gmail": "Gmail",
	"googlecalendar": "Google Calendar", "googledocs": "Google Docs",
	"googledrive": "Google Drive", "jira": "Jira", "linear": "Linear",
	"notion": "Notion", "outlook": "Outlook", "slack": "Slack",
	"stripe_mcp": "Stripe", "todoist": "Todoist",
}

// storedToolCallLabels is official _stored_tool_call_labels: only BRIDGE_TOOL_NAMES
// calls get a tool_call_labels sidecar. toolEmojis is official SkinConfig.tool_emojis
// applied the same way as agent.display.tool_labels_for_call (replace emoji when
// label.name is a key). A nil/empty map keeps the built-in label emoji typography.
func storedToolCallLabels(message *pyval.Map, toolEmojis map[string]string) *pyval.Map {
	if message == nil {
		return nil
	}
	raw, ok := message.Get("tool_calls")
	if !ok || raw == nil {
		return nil
	}
	calls, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := pyval.NewMap()
	for _, item := range calls {
		call, ok := item.(*pyval.Map)
		if !ok {
			continue
		}
		id, _ := call.Get("id")
		callID, _ := id.(string)
		fn := mapGetMap(call, "function")
		var name string
		var args any
		if fn != nil {
			if v, ok := fn.Get("name"); ok {
				name, _ = v.(string)
			}
			args, _ = fn.Get("arguments")
		}
		if callID == "" || !bridgeToolNames[name] {
			continue
		}
		labels := applyToolEmojiOverrides(labelsForCall(name, parseToolArgs(args)), toolEmojis)
		if len(labels) == 0 {
			continue
		}
		payload := make([]any, 0, len(labels))
		for _, label := range labels {
			payload = append(payload, label.asPayload())
		}
		out.Set(callID, payload)
	}
	if len(out.Keys) == 0 {
		return nil
	}
	return out
}

func mapGetAny(m *pyval.Map, k string) any {
	if m == nil {
		return nil
	}
	v, _ := m.Get(k)
	return v
}

func mapGetMap(m *pyval.Map, k string) *pyval.Map {
	v, ok := m.Get(k)
	if !ok {
		return nil
	}
	got, _ := v.(*pyval.Map)
	return got
}

func parseToolArgs(v any) *pyval.Map {
	switch t := v.(type) {
	case *pyval.Map:
		return t
	case string:
		if t == "" {
			return pyval.NewMap()
		}
		parsed, err := pyval.FromJSON([]byte(t))
		if err != nil {
			return pyval.NewMap()
		}
		m, _ := parsed.(*pyval.Map)
		if m == nil {
			return pyval.NewMap()
		}
		return m
	default:
		return pyval.NewMap()
	}
}

type toolLabel struct {
	kind, app, action, emoji, name, preview string
}

func (l toolLabel) text() string {
	if l.action != "" {
		return l.app + " · " + l.action
	}
	return l.app
}

func (l toolLabel) asPayload() *pyval.Map {
	m := pyval.NewMap()
	m.Set("kind", l.kind)
	m.Set("app", l.app)
	m.Set("action", l.action)
	m.Set("emoji", l.emoji)
	m.Set("text", l.text())
	m.Set("name", l.name)
	m.Set("preview", l.preview)
	return m
}

// applyToolEmojiOverrides is official tool_labels_for_call skin override typography:
// when label.name is present in tool_emojis, replace only the emoji field.
func applyToolEmojiOverrides(labels []toolLabel, toolEmojis map[string]string) []toolLabel {
	if len(labels) == 0 || len(toolEmojis) == 0 {
		return labels
	}
	out := make([]toolLabel, len(labels))
	for i, label := range labels {
		out[i] = label
		if emoji, ok := toolEmojis[label.name]; ok {
			out[i].emoji = emoji
		}
	}
	return out
}

func labelsForCall(functionName string, args *pyval.Map) []toolLabel {
	if args == nil {
		args = pyval.NewMap()
	}
	switch functionName {
	case "tool_search", "tool_describe":
		return bridgeLabels(functionName, args)
	case "tool_call":
		entries := argsList(args, "calls")
		if entries == nil {
			entries = []any{args}
		}
		var labels []toolLabel
		for _, item := range entries {
			entry, _ := item.(*pyval.Map)
			if entry == nil {
				entry = pyval.NewMap()
			}
			name, _ := entry.Get("name")
			nameStr, _ := name.(string)
			var callArgs any
			callArgs, _ = entry.Get("arguments")
			if label, ok := labelForToolName(nameStr, callArgs); ok {
				labels = append(labels, label)
			} else {
				labels = append(labels, unnamedLabel(callArgs))
			}
		}
		return labels
	default:
		return nil
	}
}

func bridgeLabels(functionName string, args *pyval.Map) []toolLabel {
	if functionName == "tool_search" {
		first := firstQuery(mapGetAny(args, "queries"))
		return []toolLabel{{kind: "tool", app: "Searching tools", action: first, emoji: searchEmoji, name: functionName}}
	}
	count := namesCount(mapGetAny(args, "names"))
	action := strconv.Itoa(count) + " tools"
	if count == 1 {
		action = "1 tool"
	}
	return []toolLabel{{kind: "tool", app: "Reading tool details", action: action, emoji: describeEmoji, name: functionName}}
}

func firstQuery(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case []any:
		for _, q := range t {
			s := strings.TrimSpace(asString(q))
			if s != "" {
				return s
			}
		}
	}
	return ""
}

func namesCount(v any) int {
	switch t := v.(type) {
	case string:
		return 1
	case []any:
		return len(t)
	default:
		return 0
	}
}

func argsList(args *pyval.Map, key string) []any {
	v, ok := args.Get(key)
	if !ok {
		return nil
	}
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	return arr
}

func labelForToolName(name string, arguments any) (toolLabel, bool) {
	if strings.TrimSpace(name) == "" {
		return toolLabel{}, false
	}
	if conn, tool, ok := parseConnectorName(name); ok {
		action := actionPhrase(tool, conn)
		if alias := connectorAlias(arguments); alias != "" {
			action = action + " (" + alias + ")"
		}
		return toolLabel{kind: "connector", app: appTitle(conn), action: action,
			emoji: connectorEmoji, name: name, preview: ""}, true
	}
	if strings.HasPrefix(name, mcpToolNamePrefix) {
		rest := name[len(mcpToolNamePrefix):]
		server, tool, found := strings.Cut(rest, "__")
		if found && tool != "" {
			return toolLabel{kind: "mcp", app: appTitle(server), action: actionPhrase(tool, ""),
				emoji: mcpEmoji, name: name, preview: ""}, true
		}
	}
	// Official local-tool labels are kind=tool; labels_for_call omits those
	// except as tool_call entries. This helper is only used for tool_call entries.
	return toolLabel{kind: "tool", app: appTitle(name), action: "", emoji: defaultToolEmoji,
		name: name, preview: ""}, true
}

func unnamedLabel(arguments any) toolLabel {
	return toolLabel{kind: "tool", app: "Unnamed call", action: "", emoji: defaultToolEmoji, name: "", preview: ""}
}

func parseConnectorName(name string) (connector, tool string, ok bool) {
	parts := strings.SplitN(name, "__", 3)
	if len(parts) != 3 || parts[0] != "connectors" || parts[1] == "" || parts[2] == "" {
		return "", "", false
	}
	return parts[1], parts[2], true
}

func connectorAlias(arguments any) string {
	m := parseToolArgs(arguments)
	v, ok := m.Get("connector_alias")
	if !ok {
		return ""
	}
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func appTitle(slug string) string {
	key := strings.TrimSpace(slug)
	if known, ok := appTitles[strings.ToLower(key)]; ok {
		return known
	}
	words := strings.Fields(strings.ReplaceAll(strings.ReplaceAll(key, "-", " "), "_", " "))
	for i, word := range words {
		r, size := utf8.DecodeRuneInString(word)
		if r == utf8.RuneError && size == 1 {
			continue
		}
		words[i] = string(unicode.ToUpper(r)) + word[size:]
	}
	if len(words) == 0 {
		return key
	}
	return strings.Join(words, " ")
}

func actionPhrase(tool, appSlug string) string {
	text := strings.TrimSpace(tool)
	if appSlug != "" {
		prefix := strings.ToUpper(strings.ReplaceAll(appSlug, "-", "_")) + "_"
		if len(text) >= len(prefix) && strings.EqualFold(text[:len(prefix)], prefix) {
			text = text[len(prefix):]
		}
	}
	words := strings.Fields(strings.ReplaceAll(strings.ReplaceAll(text, "-", " "), "_", " "))
	for i, word := range words {
		words[i] = strings.ToLower(word)
	}
	return strings.Join(words, " ")
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}
