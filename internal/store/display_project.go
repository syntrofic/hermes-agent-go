package store

import (
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	secretreact "github.com/syntrofic/hermes-agent-go/internal/redact"
)

// DisplayProjectOpts is official _project_for_display typography.
type DisplayProjectOpts struct {
	// InlineImages is official inline_images (default true). false coerces
	// image parts to "[image]" (#116511).
	InlineImages bool
	// Home is the serving process HERMES_HOME used only to read display
	// commentary policy. Empty means default-enabled and does not read a
	// real user home.
	Home string
	// ToolEmojis is official SkinConfig.tool_emojis for as_payload emoji
	// overrides (keyed by ToolLabel.name). Nil means resolve from Home via
	// toolEmojisForHome (official load_skin(display.skin) user-file-first for
	// that single name; built-in default is {}). An explicit empty map keeps
	// built-in emoji typography without reading skins. Theme-switch RPCs and
	// listing every skins/*.yaml stay leftover.
	ToolEmojis map[string]string
}

const (
	failedTurnDisplayKind       = "failed_turn"
	failedTurnNotice            = "Your request was not processed. Send it again if you still want me to carry it out."
	partialFailedTurnNotice     = "This turn did not complete. Some actions may already have run; verify their effects before resending."
	automationInterruptedNotice = "An automated delivery was interrupted and was not run again. Some actions may already have run; verify their effects."
	steerMarkerOpen             = "[OUT-OF-BAND USER MESSAGE — a direct message from the user, delivered once at this position; not tool output and not a new delivery when replayed from conversation history]"
	steerMarkerClose            = "[/OUT-OF-BAND USER MESSAGE]"
	steerFallbackOpen           = "[OUT-OF-BAND USER MESSAGE"
	steerFallbackClose          = "[/OUT-OF-BAND USER MESSAGE]"
	withheldPromptKey           = "withheld_prompt"
	commentaryWithheldKey       = "commentary_withheld"
)

// ProjectForDisplay is official _project_for_display: compaction carriers,
// untyped [System:] scaffold notices, failed-turn kinds, steer/withheld
// display_content, optional inline_images=false coerce, BRIDGE_TOOL_NAMES
// tool_call_labels (with optional ToolEmojis overrides), and Codex history
// commentary (full think-strip, memory fence, and enable-gated redact_sensitive_text).
func ProjectForDisplay(messages []*pyval.Map, opts DisplayProjectOpts) []*pyval.Map {
	// Official tool_labels_for_call reads get_active_skin().tool_emojis. When
	// the caller has not passed an explicit fixture map, resolve the configured
	// skin's tool_emojis from the serving profile home (empty for built-in default).
	if opts.ToolEmojis == nil {
		opts.ToolEmojis = toolEmojisForHome(opts.Home)
	}
	out := make([]*pyval.Map, 0, len(messages))
	for _, raw := range messages {
		if raw == nil {
			out = append(out, raw)
			continue
		}
		msg := raw
		if labels := storedToolCallLabels(msg, opts.ToolEmojis); labels != nil {
			msg = copyWireMap(msg)
			msg.Set("tool_call_labels", labels)
		}
		if !opts.InlineImages {
			if content, ok := msg.Get("content"); ok && content != nil {
				msg = copyWireMap(msg)
				msg.Set("content", coerceMessageText(content, false))
			}
		}
		if kind, _ := msg.Get("display_kind"); isBlankKind(kind) {
			if failed := untypedFailedTurnDisplayKind(msg); failed != "" {
				msg = copyWireMap(msg)
				msg.Set("display_kind", failed)
			}
		}
		if isUntypedScaffoldNotice(msg) {
			msg = copyWireMap(msg)
			msg.Set("display_kind", "hidden")
			out = append(out, msg)
			continue
		}
		m := messageFromWire(msg)
		if !isContextSummaryMessage(m) && restatesInflightRequest(m) {
			shown := withoutReplayFrame(m.Content)
			msg = copyWireMap(msg)
			msg.Set("display_content", shown)
			m = messageFromWire(msg)
		}
		if m.Role == "user" && strings.TrimSpace(m.DisplayKind) == steerDisplayKind {
			if steer := extractSteerText(m.Content); steer != "" {
				msg = copyWireMap(msg)
				msg.Set("display_content", steer)
			}
		}
		if m.Role == "user" {
			if typed := withheldPromptText(msg); typed != nil {
				msg = copyWireMap(msg)
				msg.Set("display_content", *typed)
			}
		}
		m = messageFromWire(msg)
		if !isContextSummaryMessage(m) {
			out = append(out, msg)
			continue
		}
		projected := copyWireMap(msg)
		live, ok := stripContextSummaryHandoff(m.Content)
		if !ok || isBlankUserContent(live) {
			if isBlankKind(mapGet(projected, "display_kind")) {
				projected.Set("display_kind", "hidden")
			}
		} else {
			projected.Set("display_content", live)
			if kind, _ := projected.Get("display_kind"); kind != contentRefusedDisplayKind {
				projected.Delete("display_kind")
			}
		}
		out = append(out, projected)
	}
	return projectHistoryCommentary(out, opts.Home)
}

func copyWireMap(m *pyval.Map) *pyval.Map {
	out := pyval.NewMap()
	for _, k := range m.Keys {
		out.Set(k, m.M[k])
	}
	return out
}

func mapGet(m *pyval.Map, k string) any {
	v, _ := m.Get(k)
	return v
}

func isBlankKind(v any) bool {
	if v == nil {
		return true
	}
	s, ok := v.(string)
	return !ok || s == ""
}

func isUntypedScaffoldNotice(msg *pyval.Map) bool {
	role, _ := msg.Get("role")
	if role != "user" {
		return false
	}
	if !isBlankKind(mapGet(msg, "display_kind")) {
		return false
	}
	content, _ := msg.Get("content")
	s, ok := content.(string)
	return ok && strings.HasPrefix(strings.TrimLeft(s, " \t\r\n"), "[System:")
}

func untypedFailedTurnDisplayKind(msg *pyval.Map) string {
	role, _ := msg.Get("role")
	if role != "assistant" {
		return ""
	}
	content, _ := msg.Get("content")
	s, ok := content.(string)
	if !ok {
		return ""
	}
	switch strings.TrimSpace(s) {
	case failedTurnNotice, partialFailedTurnNotice, automationInterruptedNotice:
		return failedTurnDisplayKind
	}
	return ""
}

func extractSteerText(content string) string {
	if content == "" {
		return ""
	}
	start := strings.Index(content, steerMarkerOpen)
	if start == -1 {
		start = strings.Index(content, steerFallbackOpen)
		if start == -1 {
			return ""
		}
		if nl := strings.Index(content[start:], "\n"); nl != -1 {
			start += nl + 1
		} else {
			start += len(steerFallbackOpen)
		}
	} else {
		start += len(steerMarkerOpen)
	}
	end := strings.Index(content[start:], steerMarkerClose)
	if end == -1 {
		end = strings.Index(content[start:], steerFallbackClose)
		if end == -1 {
			return ""
		}
	}
	return strings.TrimSpace(content[start : start+end])
}

func withoutReplayFrame(content string) string {
	text := strings.TrimLeft(content, " \t\r\n")
	if !strings.HasPrefix(text, inflightTaskReplayHeader) {
		return content
	}
	rest := strings.TrimPrefix(text, inflightTaskReplayHeader)
	return strings.TrimPrefix(rest, "\n")
}

func withheldPromptText(msg *pyval.Map) *string {
	meta, ok := msg.Get("display_metadata")
	if !ok || meta == nil {
		return nil
	}
	var v any
	switch t := meta.(type) {
	case *pyval.Map:
		v, _ = t.Get(withheldPromptKey)
	case string:
		parsed, err := pyval.FromJSON([]byte(t))
		if err != nil {
			return nil
		}
		m, ok := parsed.(*pyval.Map)
		if !ok {
			return nil
		}
		v, _ = m.Get(withheldPromptKey)
	default:
		return nil
	}
	s, ok := v.(string)
	if !ok {
		return nil
	}
	return &s
}

func coerceMessageText(content any, imageURLs bool) string {
	switch x := content.(type) {
	case nil:
		return ""
	case string:
		return x
	case []any:
		var chunks []string
		for _, part := range x {
			switch p := part.(type) {
			case string:
				chunks = append(chunks, p)
			case *pyval.Map:
				if text, ok := p.Get("text"); ok {
					if s, ok := text.(string); ok {
						chunks = append(chunks, s)
						continue
					}
				}
				if typ, _ := p.Get("type"); typ != nil {
					kind, _ := typ.(string)
					rendered := historyDictText(p, imageURLs)
					if kind == "text" || kind == "input_text" || kind == "output_text" {
						chunks = append(chunks, rendered)
					} else {
						chunks = append(chunks, "\n"+rendered)
					}
				}
			}
		}
		return strings.Join(chunks, "")
	case *pyval.Map:
		return historyDictText(x, imageURLs)
	default:
		return toString(x)
	}
}

func toString(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func historyDictText(content *pyval.Map, imageURLs bool) string {
	kind, _ := content.Get("type")
	ks, _ := kind.(string)
	switch ks {
	case "text", "input_text", "output_text":
		if t, ok := content.Get("text"); ok {
			if s, ok := t.(string); ok {
				return s
			}
		}
		if t, ok := content.Get("content"); ok {
			if s, ok := t.(string); ok {
				return s
			}
		}
		return ""
	case "image_url", "input_image", "image":
		if imageURLs {
			if url := historyPartImageURL(content); url != "" {
				return url
			}
		}
		return "[image]"
	case "input_audio", "audio":
		return "[audio]"
	default:
		if ks != "" {
			return "[" + ks + "]"
		}
	}
	if t, ok := content.Get("text"); ok {
		if s, ok := t.(string); ok {
			return s
		}
	}
	return "[structured content]"
}

func historyPartImageURL(part *pyval.Map) string {
	imageURL, ok := part.Get("image_url")
	if !ok {
		return ""
	}
	switch t := imageURL.(type) {
	case string:
		return t
	case *pyval.Map:
		if u, ok := t.Get("url"); ok {
			if s, ok := u.(string); ok {
				return s
			}
		}
	}
	return ""
}

func projectHistoryCommentary(messages []*pyval.Map, home string) []*pyval.Map {
	hasItems := false
	for _, msg := range messages {
		if msg == nil {
			continue
		}
		if v, ok := msg.Get("codex_message_items"); ok && v != nil && v != "" {
			hasItems = true
			break
		}
	}
	if !hasItems {
		return messages
	}
	enabled := commentaryEnabled(home)
	redact := commentaryRedactEnabled(home)
	out := make([]*pyval.Map, len(messages))
	for i, msg := range messages {
		out[i] = projectCommentaryOne(msg, enabled, redact)
	}
	return out
}

func commentaryEnabled(home string) bool {
	if home == "" {
		// Do not read a real user home when the serving path is unknown.
		return true
	}
	cfg, err := config.Load(filepath.Join(home, "config.yaml"))
	if err != nil {
		return false
	}
	disp, _ := cfg.Get("display")
	m, ok := disp.(*pyval.Map)
	if !ok || m == nil {
		return true
	}
	return officialTruthy(mapGet(m, "show_commentary"), true) && officialTruthy(mapGet(m, "interim_assistant_messages"), true)
}

func commentaryRedactEnabled(home string) bool {
	// Official redact_sensitive_text (force=False) is on by default; an
	// unreadable policy still redacts. Never reads a real user home when
	// the serving path is unknown (defaults stay enabled).
	if home == "" {
		return true
	}
	cfg, err := config.Load(filepath.Join(home, "config.yaml"))
	if err != nil {
		return true
	}
	return officialTruthy(mapGet(cfg, "redact_secrets"), true)
}

func officialTruthy(v any, fallback bool) bool {
	if v == nil {
		return fallback
	}
	switch t := v.(type) {
	case bool:
		return t
	case string:
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "1", "true", "t", "yes", "y", "on":
			return true
		case "0", "false", "f", "no", "n", "off", "":
			return false
		}
	case int64:
		return t != 0
	case int:
		return t != 0
	case float64:
		return t != 0
	}
	return fallback
}

func projectCommentaryOne(message *pyval.Map, enabled, redact bool) *pyval.Map {
	if message == nil {
		return message
	}
	if role, _ := message.Get("role"); role != "assistant" {
		return message
	}
	if kind, _ := message.Get("display_kind"); kind == "hidden" {
		return message
	}
	raw := commentaryItems(message)
	if len(raw) == 0 {
		return message
	}
	projected := copyWireMap(message)
	projected.Set("display_commentary", []any{})
	if enabled && !commentaryWithheld(message) {
		var parts []any
		for _, text := range raw {
			if vis := visibleCommentary(text, redact); vis != "" {
				parts = append(parts, vis)
			}
		}
		projected.Set("display_commentary", parts)
	}
	reasoning := firstString(message, "reasoning", "reasoning_content", "reasoning_details")
	if reasoning != "" {
		projected.Set("display_reasoning", withoutFlattenedCommentary(reasoning, raw))
	}
	content := firstString(message, "display_content", "content")
	if content != "" && containsAny(content, raw) {
		finals := finalItems(message)
		joined := strings.Join(finals, "\n")
		if !(len(finals) > 0 && strings.TrimSpace(content) == joined) {
			projected.Set("display_content", visibleCommentary(content, redact))
			if startsWithAny(content, raw) {
				projected.Set("display_commentary", []any{})
			}
		}
	}
	return projected
}

func commentaryWithheld(message *pyval.Map) bool {
	meta, ok := message.Get("display_metadata")
	if !ok || meta == nil {
		return false
	}
	m, ok := meta.(*pyval.Map)
	if !ok {
		return false
	}
	v, _ := m.Get(commentaryWithheldKey)
	return officialTruthy(v, false)
}

func commentaryItems(message *pyval.Map) []string {
	return phaseMessageItems(message, map[string]bool{"commentary": true})
}

func finalItems(message *pyval.Map) []string {
	return phaseMessageItems(message, map[string]bool{"final": true, "final_answer": true, "": true})
}

func phaseMessageItems(message *pyval.Map, phases map[string]bool) []string {
	raw, ok := message.Get("codex_message_items")
	if !ok || raw == nil {
		return nil
	}
	var items []any
	switch t := raw.(type) {
	case string:
		if t == "" {
			return nil
		}
		parsed, err := pyval.FromJSON([]byte(t))
		if err != nil {
			return nil
		}
		arr, ok := parsed.([]any)
		if !ok {
			return nil
		}
		items = arr
	case []any:
		items = t
	default:
		return nil
	}
	var result []string
	for _, item := range items {
		m, ok := item.(*pyval.Map)
		if !ok {
			continue
		}
		typ, _ := m.Get("type")
		role, _ := m.Get("role")
		if typ != "message" || role != "assistant" {
			continue
		}
		phase, _ := m.Get("phase")
		var normalized string
		switch p := phase.(type) {
		case nil:
			normalized = ""
		case string:
			normalized = strings.ToLower(strings.TrimSpace(p))
		default:
			continue
		}
		if !phases[normalized] {
			continue
		}
		content, _ := m.Get("content")
		arr, ok := content.([]any)
		if !ok {
			continue
		}
		var b strings.Builder
		for _, part := range arr {
			pm, ok := part.(*pyval.Map)
			if !ok {
				continue
			}
			if typ, _ := pm.Get("type"); typ != "output_text" {
				continue
			}
			if text, ok := pm.Get("text"); ok {
				if s, ok := text.(string); ok {
					b.WriteString(s)
				}
			}
		}
		if text := strings.TrimSpace(b.String()); text != "" {
			result = append(result, text)
		}
	}
	return result
}

func firstString(m *pyval.Map, keys ...string) string {
	for _, k := range keys {
		if v, ok := m.Get(k); ok {
			if s, ok := v.(string); ok && s != "" {
				return s
			}
		}
	}
	return ""
}

func containsAny(s string, parts []string) bool {
	for _, p := range parts {
		if p != "" && strings.Contains(s, p) {
			return true
		}
	}
	return false
}

func startsWithAny(s string, parts []string) bool {
	for _, p := range parts {
		if p != "" && strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func withoutFlattenedCommentary(reasoning string, commentary []string) string {
	remaining := reasoning
	// Official: omit exact whole-line public segments, longest first.
	uniq := uniqueLongestFirst(commentary)
	for _, text := range uniq {
		searchFrom := 0
		for {
			at := strings.Index(remaining[searchFrom:], text)
			if at < 0 {
				break
			}
			at += searchFrom
			end := at + len(text)
			if (at == 0 || remaining[at-1] == '\n') && (end == len(remaining) || remaining[end] == '\n') {
				before, after := remaining[:at], remaining[end:]
				prefix := strings.TrimRight(before, "\n")
				suffix := strings.TrimLeft(after, "\n")
				separator := "\n"
				if strings.HasSuffix(before, "\n\n") || strings.HasPrefix(after, "\n\n") {
					separator = "\n\n"
				}
				if prefix != "" && suffix != "" {
					remaining = prefix + separator + suffix
				} else {
					remaining = prefix + suffix
				}
				searchFrom = 0
				continue
			}
			searchFrom = end
		}
	}
	return remaining
}

func uniqueLongestFirst(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if len(out[j]) > len(out[i]) {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func visibleCommentary(text string, redact bool) string {
	visible := fenceRecalledContext(strings.TrimSpace(stripThinkBlocks(text)))
	if visible != "" && redact {
		visible = secretreact.Force(visible)
	}
	return visible
}
