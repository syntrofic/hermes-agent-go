package computeruse

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/approvals"
	"github.com/syntrofic/hermes-agent-go/internal/botdesktop"
)

type ApprovalFunc func(pattern, title, description string) (choice string, answered bool)
type LeaseFence interface {
	AssertAgentMayAct() (botdesktop.Lease, error)
	Lease() botdesktop.Lease
}
type StartFunc func(context.Context) error
type GetFunc func(context.Context, string, string, bool) (*Backend, error)

type Tool struct {
	ProfileHome  string
	SessionID    string
	Approval     ApprovalFunc
	Fence        LeaseFence
	Start        StartFunc
	Get          GetFunc
	Unrestricted bool
	// ApprovalStore is optional. Production uses the shared profile-scoped
	// grants package, while tests can observe one-shot decisions.
	ApprovalStore ApprovalStore
}

type ApprovalStore interface {
	Approved(profileHome, sessionID, pattern string) bool
	Record(profileHome, sessionID, pattern, choice string) error
}

type defaultApprovalStore struct{}

func (defaultApprovalStore) Approved(profileHome, sessionID, pattern string) bool {
	return approvals.Approved(profileHome, sessionID, pattern)
}

func (defaultApprovalStore) Record(profileHome, sessionID, pattern, choice string) error {
	return approvals.Record(profileHome, sessionID, pattern, choice)
}

var inputActions = map[string]bool{"click": true, "double_click": true, "right_click": true, "middle_click": true, "drag": true, "scroll": true, "type": true, "key": true, "set_value": true, "focus_app": true}
var knownActions = map[string]bool{"capture": true, "wait": true, "list_apps": true, "list_windows": true}
var actionSuggestions = map[string]string{"hotkey": "key", "press_key": "key", "keypress": "key", "key_combo": "key", "shortcut": "key", "type_text": "type", "input_text": "type", "screenshot": "capture", "get_window_state": "capture", "left_click": "click", "mouse_click": "click"}

var blockedKeys = []map[string]bool{
	{"cmd": true, "shift": true, "backspace": true},
	{"cmd": true, "option": true, "backspace": true},
	{"cmd": true, "ctrl": true, "q": true},
	{"cmd": true, "shift": true, "q": true},
	{"cmd": true, "option": true, "shift": true, "q": true},
	{"win": true, "l": true},
	{"ctrl": true, "option": true, "delete": true},
	{"ctrl": true, "option": true, "del": true},
	{"option": true, "f4": true},
}

var blockedTypePatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)curl\s+[^|]*\|\s*bash`),
	regexp.MustCompile(`(?i)curl\s+[^|]*\|\s*sh`),
	regexp.MustCompile(`(?i)wget\s+[^|]*\|\s*bash`),
	regexp.MustCompile(`(?i)\bsudo\s+rm\s+-[rf]`),
	regexp.MustCompile(`(?i)\brm\s+-rf\s+/\s*$`),
	regexp.MustCompile(`:\s*\(\)\s*\{\s*:\|:\s*&\s*\}`),
}

func unsafeReason(action string, args map[string]any) string {
	if action == "type" {
		text, _ := args["text"].(string)
		for _, pattern := range blockedTypePatterns {
			if pattern.MatchString(text) {
				return "blocked pattern in type text: " + pattern.String()
			}
		}
	}
	if action == "key" {
		keys, _ := args["keys"].(string)
		parts := map[string]bool{}
		aliases := map[string]string{"command": "cmd", "control": "ctrl", "alt": "option", "⌘": "cmd", "⌥": "option", "windows": "win", "super": "win", "meta": "win"}
		for _, part := range regexp.MustCompile(`\s*[+\-]\s*`).Split(strings.ToLower(keys), -1) {
			part = strings.TrimSpace(part)
			if normalized, ok := aliases[part]; ok {
				part = normalized
			}
			if part != "" {
				parts[part] = true
			}
		}
		for _, blocked := range blockedKeys {
			matches := true
			for key := range blocked {
				if !parts[key] {
					matches = false
					break
				}
			}
			if matches {
				return "blocked key combo"
			}
		}
	}
	if args["bring_to_front"] == true && args["delivery_mode"] != "foreground" {
		return "bring_to_front requires delivery_mode='foreground'"
	}
	return ""
}

func jsonText(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return `{"error":"computer_use result could not be encoded"}`
	}
	return string(data)
}

func errorResult(action, code, message string) string {
	return jsonText(map[string]any{"ok": false, "action": action, "code": code, "error": message})
}

func (t Tool) Run(ctx context.Context, args map[string]any) string {
	action := strings.ToLower(strings.TrimSpace(stringArg(args, "action", "")))
	if action == "" {
		return jsonText(map[string]any{"error": "missing `action`"})
	}
	fence := t.Fence
	if fence == nil {
		fence = botdesktop.New(t.ProfileHome)
	}
	admitted, err := fence.AssertAgentMayAct()
	if err != nil {
		return errorResult(action, "human_has_control", botdesktop.HumanHasControl.Error())
	}
	start := t.Start
	if start == nil {
		start = func(context.Context) error { return nil }
	}
	if err := start(ctx); err != nil {
		return errorResult(action, "desktop_unavailable", err.Error())
	}
	if reason := unsafeReason(action, args); reason != "" {
		return jsonText(map[string]any{"error": reason, "hint": "Dangerous system shortcuts and shell patterns are hard-blocked."})
	}
	scopes := []string{}
	if inputActions[action] {
		scopes = append(scopes, action)
	}
	if args["bring_to_front"] == true || action == "focus_app" && args["raise_window"] == true {
		scopes = append(scopes, "bring_to_front")
	}
	for _, scope := range scopes {
		if refusal := t.approve(scope, args); refusal != "" {
			return refusal
		}
	}
	get := t.Get
	if get == nil {
		get = Get
	}
	backend, err := get(ctx, t.ProfileHome, t.SessionID, t.Unrestricted)
	if err != nil {
		return jsonText(map[string]any{"error": "computer_use backend unavailable: " + err.Error(), "hint": "If the cua-driver binary is missing, run `hermes computer-use install`."})
	}
	if _, err := fence.AssertAgentMayAct(); err != nil {
		return errorResult(action, "human_has_control", botdesktop.HumanHasControl.Error())
	}
	check := func() error {
		if fence.Lease().Epoch != admitted.Epoch {
			return botdesktop.HumanHasControl
		}
		return nil
	}
	if err := check(); err != nil {
		return errorResult(action, "human_has_control", botdesktop.HumanHasControl.Error())
	}
	result := t.dispatch(ctx, backend, action, args)
	if err := check(); err != nil {
		return errorResult(action, "human_has_control", "A human took over this desktop while the action ran; its result was discarded. Tell the user what you need and re-capture once they hand back.")
	}
	return result
}

func (t Tool) approve(scope string, args map[string]any) string {
	mode := "background"
	if args["delivery_mode"] == "foreground" {
		mode = "foreground"
	}
	pattern := "cua:" + scope + ":" + mode
	bypass := t.Unrestricted
	if !bypass {
		bypass = approvals.Bypass(t.ProfileHome)
	}
	if bypass {
		return ""
	}
	store := t.ApprovalStore
	if store == nil {
		store = defaultApprovalStore{}
	}
	if store.Approved(t.ProfileHome, t.SessionID, pattern) {
		return ""
	}
	if t.Approval == nil {
		return errorResult(scope, "approval_required", fmt.Sprintf("BLOCKED: computer_use `%s` requires approval but no interactive user or gateway is present to approve it.", scope))
	}
	description := fmt.Sprintf("Allow computer_use to perform `%s`?\n\ncomputer_use: %s", scope, summarizeAction(scope, args, mode == "foreground"))
	choice, answered := t.Approval(pattern, "computer_use `"+scope+"` requires approval", description)
	if !answered || choice == "" {
		return errorResult(scope, "approval_required", fmt.Sprintf("BLOCKED: computer_use `%s` requires approval but no interactive user or gateway was available to answer.", scope))
	}
	choice = strings.ToLower(strings.TrimSpace(choice))
	switch choice {
	case "deny", "decline", "reject", "cancelled", "cancel", "timeout":
		return errorResult(scope, "approval_denied", "denied by user")
	case "once", "session", "always", "accept", "approved", "allow":
		canonical := choice
		if canonical == "accept" || canonical == "approved" || canonical == "allow" {
			canonical = "once"
		}
		if canonical == "session" || canonical == "always" {
			if err := store.Record(t.ProfileHome, t.SessionID, pattern, canonical); err != nil {
				return errorResult(scope, "approval_persistence_failed", "The approval was granted but could not be saved. No desktop action was taken. "+err.Error())
			}
		}
		return ""
	default:
		return errorResult(scope, "approval_denied", "unrecognized approval response")
	}
}

func summarizeAction(action string, args map[string]any, foreground bool) string {
	suffix := ""
	if foreground {
		suffix = " [FOREGROUND — briefly raises the window / changes focus]"
	}
	switch action {
	case "click", "double_click", "right_click", "middle_click":
		where := ""
		if args["element"] != nil {
			where = fmt.Sprintf(" element #%v", args["element"])
		} else if args["coordinate"] != nil {
			where = fmt.Sprintf(" at %v", args["coordinate"])
		}
		return action + where + suffix
	case "drag":
		return fmt.Sprintf("drag %v → %v%s", firstNonNil(args["from_element"], args["from_coordinate"]), firstNonNil(args["to_element"], args["to_coordinate"]), suffix)
	case "scroll":
		return fmt.Sprintf("scroll %v x%v%s", args["direction"], args["amount"], suffix)
	case "type":
		text := stringArg(args, "text", "")
		if len([]rune(text)) > 60 {
			text = string([]rune(text)[:60]) + "..."
		}
		return fmt.Sprintf("type %q%s", text, suffix)
	case "key":
		return fmt.Sprintf("key %q%s", stringArg(args, "keys", ""), suffix)
	case "focus_app":
		return fmt.Sprintf("focus %q%s", stringArg(args, "app", ""), suffix)
	case "bring_to_front":
		return "bring target window to front" + suffix
	default:
		return action + suffix
	}
}

func firstNonNil(values ...any) any {
	for _, value := range values {
		if value != nil {
			return value
		}
	}
	return nil
}

func stringArg(args map[string]any, key, fallback string) string {
	value, ok := args[key].(string)
	if !ok {
		return fallback
	}
	return value
}

func intArg(args map[string]any, key string) *int {
	value, ok := positiveInt(args[key])
	if !ok {
		return nil
	}
	return &value
}

func coordinateArg(args map[string]any, key string) (*int, *int) {
	values, ok := args[key].([]any)
	if !ok || len(values) != 2 {
		return nil, nil
	}
	x, xOK := positiveInt(values[0])
	y, yOK := positiveInt(values[1])
	if !xOK || !yOK {
		return nil, nil
	}
	return &x, &y
}

func scrollCoordinateArg(args map[string]any) (*int, *int) {
	values, ok := args["coordinate"].([]any)
	if !ok || len(values) != 2 {
		return nil, nil
	}
	var x, y *int
	if values[0] != nil {
		if parsed, ok := positiveInt(values[0]); ok {
			x = &parsed
		}
	}
	if values[1] != nil {
		if parsed, ok := positiveInt(values[1]); ok {
			y = &parsed
		}
	}
	return x, y
}

func (t Tool) dispatch(ctx context.Context, backend *Backend, action string, args map[string]any) string {
	if !inputActions[action] && !knownActions[action] {
		message := fmt.Sprintf("unknown action %q", action)
		if hint := actionSuggestions[action]; hint != "" {
			message += fmt.Sprintf(" — did you mean %q? See the action enum in the tool schema.", hint)
		}
		return jsonText(map[string]any{"error": message})
	}
	if inputActions[action] && stringArg(args, "app", "") != "" {
		requested := strings.ToLower(strings.TrimSpace(stringArg(args, "app", "")))
		current := strings.ToLower(backend.lastApp)
		if current != "" && requested != "" && !strings.Contains(current, requested) && !strings.Contains(requested, current) {
			return jsonText(map[string]any{"ok": false, "action": action, "code": "input_target_mismatch", "error": fmt.Sprintf("%s would go to the current target %q, not %q — input actions always hit the sticky target from the last capture/focus_app. Call capture(app=%q) or focus_app first, then retry.", action, backend.lastApp, requested, requested)})
		}
	}
	delivery := stringArg(args, "delivery_mode", "")
	bringToFront := args["bring_to_front"] == true
	var result ActionResult
	switch action {
	case "capture":
		mode := stringArg(args, "mode", "som")
		capture, err := backend.Capture(ctx, mode, stringArg(args, "app", ""), intArg(args, "pid"), intArg(args, "window_id"))
		if err != nil {
			return jsonText(map[string]any{"error": "capture failed: " + err.Error()})
		}
		return jsonText(CaptureResponse(t.ProfileHome, t.SessionID, capture))
	case "click", "double_click", "right_click", "middle_click":
		button := stringArg(args, "button", "left")
		count := 1
		if action == "double_click" {
			count = 2
		}
		if action == "right_click" {
			button = "right"
		}
		if action == "middle_click" {
			button = "middle"
		}
		x, y := coordinateArg(args, "coordinate")
		result = backend.Click(intArg(args, "element"), x, y, button, count, stringList(args["modifiers"]), delivery, bringToFront)
		result.Action = action
	case "drag":
		fromX, fromY := coordinateArg(args, "from_coordinate")
		toX, toY := coordinateArg(args, "to_coordinate")
		result = backend.Drag(intArg(args, "from_element"), intArg(args, "to_element"), fromX, fromY, toX, toY, stringArg(args, "button", "left"), stringList(args["modifiers"]), delivery, bringToFront)
	case "scroll":
		x, y := scrollCoordinateArg(args)
		amount := 3
		if value, ok := positiveInt(args["amount"]); ok {
			amount = value
		}
		direction := stringArg(args, "direction", "down")
		result = backend.Scroll(intArg(args, "element"), x, y, direction, amount, stringList(args["modifiers"]), delivery, bringToFront)
	case "type":
		result = backend.TypeText(stringArg(args, "text", ""), delivery, bringToFront)
		result.Action = action
	case "key":
		result = backend.Key(stringArg(args, "keys", ""), delivery, bringToFront)
		result.Action = action
	case "set_value":
		value, exists := args["value"]
		if !exists || value == nil {
			return jsonText(map[string]any{"error": "set_value requires `value`"})
		}
		text := fmt.Sprint(value)
		result = backend.SetValue(text, intArg(args, "element"))
	case "wait":
		seconds := 1.0
		if value, ok := number(args["seconds"]); ok {
			seconds = value
		}
		if err := backend.Wait(ctx, seconds); err != nil {
			return jsonText(map[string]any{"error": "wait failed: " + err.Error()})
		}
		result = ActionResult{OK: true, Action: action, Message: fmt.Sprintf("waited %.2fs", seconds)}
	case "list_apps":
		apps, err := backend.ListApps(ctx)
		if err != nil {
			return jsonText(map[string]any{"error": err.Error()})
		}
		return jsonText(map[string]any{"apps": apps, "count": len(apps)})
	case "list_windows":
		windows, err := backend.ListWindows(ctx)
		if err != nil {
			return jsonText(map[string]any{"error": err.Error()})
		}
		return jsonText(map[string]any{"windows": windows, "count": len(windows)})
	case "focus_app":
		app := stringArg(args, "app", "")
		if app == "" {
			return jsonText(map[string]any{"error": "focus_app requires `app`"})
		}
		result = backend.FocusApp(ctx, app, args["raise_window"] == true)
	}
	if args["capture_after"] == true && result.OK {
		mode := LoadSettings(t.ProfileHome).CaptureAfterMode
		var capture Capture
		var err error
		if backend.lastTargetPID > 0 && backend.lastTargetWindow > 0 {
			pid, windowID := backend.lastTargetPID, backend.lastTargetWindow
			capture, err = backend.Capture(ctx, mode, "", &pid, &windowID)
		} else {
			capture, err = backend.Capture(ctx, mode, backend.lastApp, nil, nil)
		}
		if err == nil {
			response := CaptureResponse(t.ProfileHome, t.SessionID, capture)
			payload := result.Payload()
			response.ActionResult = payload
			if len(response.Content) > 0 {
				prefix := jsonText(payload) + "\n\n" + response.TextSummary
				response.Content[0]["text"] = prefix
				response.TextSummary = prefix
			} else {
				var textPayload map[string]any
				if json.Unmarshal([]byte(response.TextSummary), &textPayload) == nil {
					for key, value := range payload {
						textPayload[key] = value
					}
					response.TextSummary = jsonText(textPayload)
				}
			}
			return jsonText(response)
		}
	}
	return jsonText(result.Payload())
}

func stringList(value any) []string {
	items, ok := value.([]any)
	if !ok {
		if strings, ok := value.([]string); ok {
			return strings
		}
		return nil
	}
	out := []string{}
	for _, item := range items {
		if text, ok := item.(string); ok {
			out = append(out, text)
		}
	}
	return out
}
