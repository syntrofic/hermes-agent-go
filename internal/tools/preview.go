package tools

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

var (
	localhostTarget = regexp.MustCompile(`(?i)^(localhost|127\.0\.0\.1|0\.0\.0\.0|\[::1\])(:[0-9]+)?(/|$)`)
	domainTarget    = regexp.MustCompile(`(?i)^[\w.-]+\.[a-z]{2,}(:[0-9]+)?(/.*)?$`)
)

func normalizePreviewTarget(raw string) string {
	value := strings.Trim(strings.TrimSpace(raw), "`")
	if value == "" || strings.Contains(value, "://") || strings.HasPrefix(value, "/") ||
		strings.HasPrefix(value, "./") || strings.HasPrefix(value, "../") ||
		strings.HasPrefix(value, "~") || strings.HasPrefix(value, "file:") {
		return value
	}
	if localhostTarget.MatchString(value) {
		return "http://" + value
	}
	if domainTarget.MatchString(value) {
		return "https://" + value
	}
	return value
}

// NormalizePreviewTarget is the shared desktop open/close normalizer.
func NormalizePreviewTarget(raw string) string { return normalizePreviewTarget(raw) }

func previewLocalPath(target string) string {
	raw := strings.TrimSpace(target)
	if raw == "" {
		return ""
	}
	if strings.Contains(raw, "://") {
		parsed, err := url.Parse(raw)
		if err != nil || !strings.EqualFold(parsed.Scheme, "file") {
			return ""
		}
		path, err := url.PathUnescape(parsed.Path)
		if err != nil {
			return ""
		}
		if parsed.Host != "" && parsed.Host != "localhost" {
			return "//" + parsed.Host + path
		}
		if runtime.GOOS == "windows" && len(path) >= 3 && path[0] == '/' && path[2] == ':' {
			path = path[1:]
		}
		return path
	}
	if strings.HasPrefix(raw, "~/") || raw == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(raw, "~"))
		}
	}
	return raw
}

// PreviewLocalPath resolves file targets for the desktop directory guard.
func PreviewLocalPath(target string) string { return previewLocalPath(target) }

func emitDesktopEvent(env Env, event string, payload map[string]any, failurePrefix, desktopOnly string, result map[string]any) string {
	if env.Desktop == nil {
		return toolErrorJSON(desktopOnly)
	}
	if err := env.Desktop.ShowTip(payload); err != nil {
		return toolErrorJSON(failurePrefix + err.Error())
	}
	return officialJSON(result)
}

// DesktopPreview implements desktop_preview open, close, and read actions.
func DesktopPreview(args map[string]any, env Env) string {
	action := strings.TrimSpace(argString(args, "action", ""))
	switch action {
	case "open", "close":
		if env.Desktop == nil {
			return toolErrorJSON("The preview pane is only available in the Hermes desktop app.")
		}
		return env.Desktop.DesktopPreview(action, args)
	case "read":
		if env.Desktop == nil {
			return toolErrorJSON("preview read must run inside a desktop session (no GUI callback here).")
		}
		return env.Desktop.DesktopPreview(action, args)
	default:
		return toolErrorJSON("action must be one of: open, close, read.")
	}
}

// DrivePreview implements the in-app browser interaction tool.
func DrivePreview(args map[string]any, env Env) string {
	if env.Desktop == nil {
		return toolErrorJSON("drive_preview is only available in the Hermes desktop app.")
	}
	action := strings.ToLower(strings.TrimSpace(argString(args, "action", "")))
	actions := []string{"elements", "click", "hover", "type", "scroll", "press", "strobe", "back", "forward", "reload"}
	if !oneOf(action, actions) {
		return toolErrorJSON("action must be one of: " + strings.Join(actions, ", ") + ".")
	}
	ref := argString(args, "ref", "")
	selector := argString(args, "selector", "")
	if oneOf(action, []string{"click", "hover", "type", "press"}) && ref == "" && selector == "" {
		return toolErrorJSON(fmt.Sprintf("%s needs a ref from action='elements' (e.g. 'btn-sign-in') or a CSS selector.", action))
	}
	if action == "type" && args["text"] == nil {
		return toolErrorJSON("type needs the text to enter.")
	}
	if action == "press" && argString(args, "key", "") == "" {
		return toolErrorJSON("press needs a key, e.g. 'Enter' or 'Escape'.")
	}
	to := ""
	if args["to"] != nil {
		to = argString(args, "to", "")
		if !oneOf(to, []string{"top", "bottom"}) {
			return toolErrorJSON("to must be one of: top, bottom.")
		}
	}
	payload := map[string]any{"action": action}
	for _, key := range []string{"ref", "selector", "text", "key", "submit", "to", "full", "allow_shortcut"} {
		if args[key] != nil {
			payload[key] = args[key]
		}
	}
	for _, pair := range [][2]string{{"amount", "amount"}, {"max", "max"}} {
		if args[pair[0]] == nil {
			continue
		}
		n, ok := pythonInt(args[pair[0]])
		if !ok {
			return toolErrorJSON("amount and max must be integers.")
		}
		payload[pair[1]] = n
	}
	raw := env.Desktop.DrivePreview(payload)
	if strings.TrimSpace(raw) == "" {
		return toolErrorJSON("No GUI window answered with a page: no preview tab is open. Open a page with open_preview first. If the pane IS open, the desktop app may be older than this backend — its bridge-unavailable error names that case.")
	}
	return redact.RedactPreviewJSON(env.HermesHome, gatewayPassthroughJSON(raw))
}

// AnnotatePreview implements persistent preview annotations.
func AnnotatePreview(args map[string]any, env Env) string {
	if env.Desktop == nil {
		return toolErrorJSON("annotate_preview is only available in the Hermes desktop app.")
	}
	action := strings.ToLower(strings.TrimSpace(argString(args, "action", "")))
	if action == "" {
		action = "add"
	}
	if !oneOf(action, []string{"add", "hold", "remove", "clear"}) {
		return toolErrorJSON("action must be one of: add, hold, remove, clear.")
	}
	ref := argString(args, "ref", "")
	selector := argString(args, "selector", "")
	if oneOf(action, []string{"add", "remove"}) && ref == "" && selector == "" {
		return toolErrorJSON(fmt.Sprintf("%s needs a ref from drive_preview action='elements' (e.g. 'btn-sign-in') or a CSS selector.", action))
	}
	wire := map[string]string{"add": "pin", "hold": "hold", "remove": "unpin", "clear": "unpin"}[action]
	payload := map[string]any{"action": wire}
	if action != "clear" && action != "hold" {
		if args["ref"] != nil {
			payload["ref"] = args["ref"]
		}
		if args["selector"] != nil {
			payload["selector"] = args["selector"]
		}
	}
	if args["label"] != nil {
		payload["text"] = args["label"]
	}
	raw := env.Desktop.AnnotatePreview(payload)
	if strings.TrimSpace(raw) == "" {
		return toolErrorJSON("No GUI window answered with a page: no preview tab is open. Open a page with open_preview first. If the pane IS open, the desktop app may be older than this backend — its bridge-unavailable error names that case.")
	}
	return gatewayPassthroughJSON(raw)
}

// GUITour implements app and preview guided tours.
func GUITour(args map[string]any, env Env) string {
	if env.Desktop == nil {
		return toolErrorJSON("tour is only available in the Hermes desktop app.")
	}
	if !env.Desktop.DesktopEnabled("in_app_tours", true) {
		return toolErrorJSON("tour is only available in the Hermes desktop app.")
	}
	action := strings.ToLower(strings.TrimSpace(argString(args, "action", "")))
	actions := []string{"targets", "show", "start", "next", "prev", "stop"}
	if !oneOf(action, actions) {
		return toolErrorJSON("action must be one of: " + strings.Join(actions, ", ") + ".")
	}
	surface := strings.ToLower(strings.TrimSpace(argString(args, "surface", "")))
	if surface == "" {
		surface = "app"
	}
	if !oneOf(surface, []string{"app", "preview"}) {
		return toolErrorJSON("surface must be one of: app, preview.")
	}
	if args["side"] != nil && !oneOf(argString(args, "side", ""), []string{"top", "right", "bottom", "left"}) {
		return toolErrorJSON("side must be one of: top, right, bottom, left.")
	}
	if args["preset"] != nil && !oneOf(argString(args, "preset", ""), []string{"quick", "full"}) {
		return toolErrorJSON("preset must be one of: quick, full.")
	}
	if args["preset"] != nil && args["steps"] != nil {
		return toolErrorJSON("preset picks a built-in tour; pass steps or preset, not both.")
	}
	selector := argString(args, "selector", "")
	title := argString(args, "title", "")
	text := argString(args, "text", "")
	if action == "show" && selector == "" && title == "" && text == "" {
		return toolErrorJSON("show needs a selector (and/or title/text for the popover).")
	}
	if action == "start" && args["steps"] == nil && surface != "app" {
		return toolErrorJSON("The built-in tour runs on surface='app'; pass steps for a preview tour.")
	}
	if action == "start" && args["steps"] != nil {
		steps, ok := args["steps"].([]any)
		if !ok || len(steps) == 0 {
			return toolErrorJSON("start needs a non-empty steps array, or no steps for the built-in tour.")
		}
		for i, item := range steps {
			step, ok := item.(map[string]any)
			if !ok {
				return toolErrorJSON(fmt.Sprintf("steps[%d] must be an object.", i))
			}
			if argString(step, "selector", "") == "" &&
				argString(step, "title", "") == "" &&
				argString(step, "text", "") == "" {
				return toolErrorJSON(fmt.Sprintf("steps[%d] needs a selector and/or title/text.", i))
			}
		}
	}
	payload := map[string]any{"action": action, "surface": surface}
	for _, key := range []string{"selector", "title", "text", "side", "steps", "step_index", "preset"} {
		if args[key] != nil {
			payload[key] = args[key]
		}
	}
	raw := env.Desktop.GUITour(payload)
	if strings.TrimSpace(raw) == "" {
		return toolErrorJSON("The tour request timed out, or no GUI window answered. For surface='preview' open a page in the preview pane first.")
	}
	return gatewayPassthroughJSON(raw)
}

// ShowTip emits the renderer's non-blocking tip event.
func ShowTip(args map[string]any, env Env) string {
	text := strings.TrimSpace(argString(args, "text", ""))
	selector := strings.TrimSpace(argString(args, "selector", ""))
	if text == "" {
		return toolErrorJSON("tip needs text — the one line the bubble says.")
	}
	if selector == "" {
		return toolErrorJSON("tip needs a selector to point at. Call tour(action='targets') to see what's on screen and prefer a target reporting stable: true.")
	}
	if side := argString(args, "side", ""); side != "" && !oneOf(side, []string{"top", "right", "bottom", "left"}) {
		return toolErrorJSON("side must be one of: top, right, bottom, left.")
	}
	if env.Desktop == nil || !env.Desktop.DesktopEnabled("in_app_tips", true) {
		return toolErrorJSON("tip is only available in the Hermes desktop app.")
	}
	payload := map[string]any{"selector": selector, "text": text}
	for _, key := range []string{"title", "side"} {
		if value := argString(args, key, ""); value != "" {
			payload[key] = value
		}
	}
	return emitDesktopEvent(env, "tip.show", payload, "Failed to show the tip: ",
		"tip is only available in the Hermes desktop app.", map[string]any{"success": true, "selector": selector})
}

// ReactToMessage persists a durable tapback and paints it live.
func ReactToMessage(args map[string]any, env Env) string {
	emoji := strings.TrimSpace(argString(args, "emoji", ""))
	if env.TaskID == "" {
		return toolErrorJSON("No active session — reactions need a persisted conversation.")
	}
	profile := env.HermesHome
	if profile == "" {
		return toolErrorJSON("Session storage is unavailable.")
	}
	db, err := store.Open(store.DefaultPath(profile))
	if err != nil {
		return toolErrorJSON("Session storage is unavailable.")
	}
	defer db.Close()
	var rowID int64
	role := "user"
	if args["message_row_id"] != nil {
		parsed, ok := pythonInt(args["message_row_id"])
		if !ok {
			return toolErrorJSON("message_row_id must be an integer.")
		}
		rowID = int64(parsed)
		role, _, err = db.MessageRoleInSession(env.TaskID, rowID)
		if err != nil {
			return toolErrorJSON("Session storage is unavailable.")
		}
	} else {
		back, ok := pythonInt(args["messages_back"])
		if args["messages_back"] != nil && !ok {
			return toolErrorJSON("messages_back must be an integer.")
		}
		if back < 0 {
			back = 0
		}
		var found bool
		rowID, found, err = db.LatestUserRowID(env.TaskID, back)
		if err != nil {
			return toolErrorJSON("Session storage is unavailable.")
		}
		if !found {
			if back > 0 {
				return toolErrorJSON(fmt.Sprintf("No user message found %d back.", back))
			}
			return toolErrorJSON("No user message to react to yet.")
		}
	}
	reactions, found, err := db.SetMessageReaction(env.TaskID, rowID, emoji, "agent", time.Now())
	if err != nil {
		return toolErrorJSON("Failed to set the reaction: " + err.Error())
	}
	if !found {
		return toolErrorJSON(fmt.Sprintf("Message %d is not part of this conversation.", rowID))
	}
	wire := make([]map[string]any, 0, len(reactions))
	for _, reaction := range reactions {
		item := map[string]any{"emoji": reaction.Emoji, "author": reaction.Author, "at": reaction.At}
		if reaction.Seen {
			item["seen"] = true
		}
		wire = append(wire, item)
	}
	payload := map[string]any{"row_id": rowID, "reactions": wire, "role": role}
	if env.Desktop != nil {
		// Painting is best-effort. The durable reaction has already succeeded.
		_ = env.Desktop.ReactToMessage(payload)
	}
	return officialJSON(map[string]any{"success": true, "row_id": rowID, "reactions": wire})
}

func pythonInt(value any) (int, bool) {
	switch v := value.(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case float64:
		return int(v), true
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return int(n), true
		}
		n, err := v.Float64()
		return int(n), err == nil
	case bool:
		if v {
			return 1, true
		}
		return 0, true
	case string:
		v = strings.TrimSpace(v)
		if v == "" {
			return 0, false
		}
		negative := false
		if v[0] == '+' || v[0] == '-' {
			negative = v[0] == '-'
			v = v[1:]
		}
		runes := []rune(v)
		if len(runes) == 0 {
			return 0, false
		}
		digits := make([]rune, 0, len(runes))
		previousDigit := false
		for i, r := range runes {
			if r == '_' {
				if !previousDigit || i+1 >= len(runes) {
					return 0, false
				}
				if _, ok := pythonDecimalDigit(runes[i+1]); !ok {
					return 0, false
				}
				previousDigit = false
				continue
			}
			digit, ok := pythonDecimalDigit(r)
			if !ok {
				return 0, false
			}
			digits = append(digits, rune('0'+digit))
			previousDigit = true
		}
		n, err := strconv.ParseInt(string(digits), 10, 64)
		if err != nil {
			return 0, false
		}
		if negative {
			n = -n
		}
		return int(n), true
	default:
		return 0, false
	}
}

func gatewayPassthroughJSON(raw string) string {
	if json.Valid([]byte(raw)) {
		if value, err := pyval.FromJSON([]byte(raw)); err == nil {
			return pyval.JSONDumps(value)
		}
	}
	fallback := pyval.NewMap()
	fallback.Set("text", raw)
	return pyval.JSONDumps(fallback)
}

func pythonDecimalDigit(r rune) (int, bool) {
	if r >= '0' && r <= '9' {
		return int(r - '0'), true
	}
	if !unicode.IsDigit(r) {
		return 0, false
	}
	for _, entry := range unicode.Digit.R16 {
		if r >= rune(entry.Lo) && r <= rune(entry.Hi) && (r-rune(entry.Lo))%rune(entry.Stride) == 0 {
			return int((r - rune(entry.Lo)) / rune(entry.Stride)), true
		}
	}
	for _, entry := range unicode.Digit.R32 {
		lo, hi, stride := rune(entry.Lo), rune(entry.Hi), rune(entry.Stride)
		if r >= lo && r <= hi && (r-lo)%stride == 0 {
			return int((r - lo) / stride), true
		}
	}
	return 0, false
}

// PythonInt mirrors Python int coercion for tool integer arguments.
func PythonInt(value any) (int, bool) { return pythonInt(value) }

func oneOf(value string, allowed []string) bool {
	for _, candidate := range allowed {
		if value == candidate {
			return true
		}
	}
	return false
}

func toolErrorJSON(message string) string {
	return officialJSON(map[string]any{"error": message})
}
