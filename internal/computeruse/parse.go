package computeruse

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/mcp"
)

type Window struct {
	AppName   string  `json:"app_name"`
	PID       int     `json:"pid"`
	WindowID  int     `json:"window_id"`
	OffScreen bool    `json:"off_screen"`
	Title     string  `json:"title"`
	ZIndex    float64 `json:"z_index"`
}

type Element struct {
	Index        int    `json:"index"`
	Role         string `json:"role"`
	Label        string `json:"label"`
	Bounds       [4]int `json:"bounds"`
	App          string `json:"app,omitempty"`
	ElementToken string `json:"element_token,omitempty"`
}

type Capture struct {
	Mode          string
	Width         int
	Height        int
	Base64        string
	MIME          string
	Elements      []Element
	App           string
	WindowTitle   string
	Bytes         int
	Note          string
	AXMaxElements int
}

func (c Capture) HasImage() bool { return c.Base64 != "" && c.Mode != "ax" }

type ActionResult struct {
	OK           bool
	Action       string
	Message      string
	Meta         map[string]any
	Verified     *bool
	Effect       string
	Escalation   map[string]any
	Path         string
	Degraded     *bool
	DeliveryMode string
	Code         string
}

func (r ActionResult) Payload() map[string]any {
	payload := map[string]any{"ok": r.OK, "action": r.Action}
	if r.Message != "" {
		payload["message"] = r.Message
	}
	if r.Verified != nil {
		payload["verified"] = *r.Verified
	}
	if r.Effect != "" {
		payload["effect"] = r.Effect
	}
	if r.Escalation != nil {
		payload["escalation"] = r.Escalation
	}
	if r.Path != "" {
		payload["path"] = r.Path
	}
	if r.Degraded != nil {
		payload["degraded"] = *r.Degraded
	}
	if r.DeliveryMode != "" {
		payload["delivery_mode"] = r.DeliveryMode
	}
	if r.Code != "" {
		payload["code"] = r.Code
	}
	if len(r.Meta) > 0 {
		payload["meta"] = r.Meta
	}
	payload["verdict"] = classifyActionResult(r)
	return payload
}

func classifyActionResult(result ActionResult) map[string]any {
	if result.Effect == "confirmed" || result.Verified != nil && *result.Verified {
		return map[string]any{"decision": "done"}
	}
	if result.Effect == "unverifiable" {
		return map[string]any{
			"decision": "verify_fresh_state",
			"hint":     "Input was delivered but not confirmed. Re-capture and check the result BEFORE any retry — do not repeat the input on an escalation recommendation alone.",
		}
	}
	if result.Effect == "suspected_noop" || !result.OK || result.Code != "" {
		verdict := map[string]any{"decision": "escalate", "hint": "The input likely did not land. Climb one rung following `recommended`: 'px' → re-issue by coordinate; 'foreground' (or a failed pixel click) → re-issue with delivery_mode='foreground' (separate approval). Do not predict the rung from the app being Electron/Chromium — react to this signal."}
		if result.Escalation != nil {
			if recommended, ok := result.Escalation["recommended"].(string); ok && recommended != "" {
				verdict["recommended"] = recommended
			}
		}
		if result.Action == "type" || result.Action == "type_text" {
			delivered, deliveredOK := intField(result.Meta, "delivered_chars")
			requested, requestedOK := intField(result.Meta, "requested_chars")
			if result.Code == "type_text_incomplete" && deliveredOK && requestedOK && requested > 0 && delivered <= 0 {
				verdict["recommended"] = "set_value"
				verdict["hint"] = "0 characters landed: this input drops synthetic keystrokes, so no delivery rung will fix it. Climb to the set_value action on the field's element index instead — it is an action, not a delivery mode, and sets the value through the accessibility API, bypassing event filtering. Re-capture first if the index is stale."
			}
		}
		return verdict
	}
	return map[string]any{"decision": "verify_fresh_state", "hint": "Transport succeeded but the effect is unproven. Re-capture and confirm before continuing."}
}

func intField(values map[string]any, key string) (int, bool) {
	value, ok := values[key]
	if !ok {
		return 0, false
	}
	switch n := value.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		return int(n), true
	case json.Number:
		parsed, err := n.Int64()
		return int(parsed), err == nil
	default:
		return 0, false
	}
}

func rawText(r mcp.CallToolRawResult) string {
	parts := []string{}
	for _, part := range r.Content {
		if part.Type == "" || part.Type == "text" {
			parts = append(parts, part.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func rawData(r mcp.CallToolRawResult) any {
	text := strings.TrimSpace(rawText(r))
	if strings.HasPrefix(text, "{") || strings.HasPrefix(text, "[") {
		var value any
		if json.Unmarshal([]byte(text), &value) == nil {
			return value
		}
	}
	if text != "" {
		return text
	}
	return nil
}

func rawFailure(r mcp.CallToolRawResult) string {
	parts := []string{}
	if value := rawData(r); value != nil {
		if object, ok := value.(map[string]any); ok {
			if message, ok := object["message"].(string); ok && message != "" {
				parts = append(parts, message)
			}
		} else if text, ok := value.(string); ok {
			parts = append(parts, text)
		}
	}
	if r.StructuredContent != nil {
		if message, ok := r.StructuredContent["message"].(string); ok && message != "" {
			parts = append(parts, message)
		}
	}
	if len(parts) == 0 {
		parts = append(parts, rawText(r))
	}
	if len(parts) == 0 {
		return "cua-driver returned an error"
	}
	return strings.Join(parts, "\n")
}

func rawImage(r mcp.CallToolRawResult) (data, mime string) {
	for _, part := range r.Content {
		if part.Type == "image" && part.Data != "" {
			mime = part.MIME
			if mime == "" {
				if strings.HasPrefix(part.Data, "/9j/") {
					mime = "image/jpeg"
				} else {
					mime = "image/png"
				}
			}
			return part.Data, mime
		}
	}
	if r.StructuredContent != nil {
		for _, key := range []string{"screenshot_png_b64", "png_b64"} {
			if encoded, ok := r.StructuredContent[key].(string); ok && encoded != "" {
				mime, _ = r.StructuredContent["screenshot_mime_type"].(string)
				if mime == "" {
					mime, _ = r.StructuredContent["mime_type"].(string)
				}
				if mime == "" {
					if strings.HasPrefix(encoded, "/9j/") {
						mime = "image/jpeg"
					} else {
						mime = "image/png"
					}
				}
				return encoded, mime
			}
		}
	}
	return "", ""
}

func resultImageDimensions(encoded string) (int, int) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return 0, 0
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || config.Width <= 0 || config.Height <= 0 {
		return 0, 0
	}
	return config.Width, config.Height
}

func positiveInt(value any) (int, bool) {
	var parsed int64
	switch n := value.(type) {
	case int:
		parsed = int64(n)
	case int64:
		parsed = n
	case float64:
		if math.Trunc(n) != n {
			return 0, false
		}
		parsed = int64(n)
	case json.Number:
		var err error
		parsed, err = n.Int64()
		if err != nil {
			return 0, false
		}
	case string:
		var err error
		parsed, err = strconv.ParseInt(strings.TrimSpace(n), 10, 64)
		if err != nil {
			return 0, false
		}
	default:
		return 0, false
	}
	return int(parsed), parsed > 0 && int64(int(parsed)) == parsed
}

func allDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}

func optionalInt(value any) *int {
	if parsed, ok := positiveInt(value); ok {
		return &parsed
	}
	return nil
}

func windowsFromResult(result mcp.CallToolRawResult) []Window {
	var candidates []any
	if result.StructuredContent != nil {
		candidates = append(candidates, result.StructuredContent["windows"])
	}
	if data, ok := rawData(result).(map[string]any); ok {
		candidates = append(candidates, data["windows"], data["_legacy_windows"])
	}
	candidates = append(candidates, result.StructuredContent)
	windows := []Window{}
	for _, candidate := range candidates {
		items, ok := candidate.([]any)
		if !ok {
			continue
		}
		for _, item := range items {
			row, ok := item.(map[string]any)
			if !ok {
				continue
			}
			pid, pidOK := positiveInt(row["pid"])
			windowID, windowOK := positiveInt(row["window_id"])
			if !pidOK || !windowOK {
				continue
			}
			zIndex, _ := number(row["z_index"])
			windows = append(windows, Window{
				AppName: stringField(row, "app_name"), PID: pid, WindowID: windowID,
				OffScreen: row["is_on_screen"] == false, Title: stringField(row, "title"), ZIndex: zIndex,
			})
		}
		if len(windows) > 0 {
			return windows
		}
	}
	return windows
}

func appsFromResult(result mcp.CallToolRawResult) []map[string]any {
	var candidates []any
	if result.StructuredContent != nil {
		candidates = append(candidates, result.StructuredContent["apps"])
	}
	if data, ok := rawData(result).(map[string]any); ok {
		candidates = append(candidates, data["apps"], data)
	}
	for _, candidate := range candidates {
		if apps, ok := candidate.([]any); ok && len(apps) > 0 {
			out := make([]map[string]any, 0, len(apps))
			for _, item := range apps {
				if app, ok := item.(map[string]any); ok {
					out = append(out, app)
				}
			}
			return out
		}
	}
	seen := map[string]bool{}
	apps := []map[string]any{}
	for _, window := range windowsFromResult(result) {
		key := fmt.Sprintf("%s:%d", window.AppName, window.PID)
		if window.AppName != "" && !seen[key] {
			seen[key] = true
			apps = append(apps, map[string]any{"name": window.AppName, "pid": window.PID})
		}
	}
	return apps
}

func stringField(row map[string]any, key string) string {
	value, _ := row[key].(string)
	return value
}

func number(value any) (float64, bool) {
	switch n := value.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		parsed, err := n.Float64()
		return parsed, err == nil
	default:
		return 0, false
	}
}

var elementLine = regexp.MustCompile(`(?m)^\s*(?:-\s+)?\[(\d+)\]\s+(\w+)(?:\s*=\s*"([^"]*)"|\s+"([^"]*)"|\s+\(([^)]*)\))?(?:\s+(?:\(\d+\)\s+)?id=([^\s\[\]]+))?`)

func elementsFromResult(result mcp.CallToolRawResult) ([]Element, string) {
	if result.StructuredContent != nil {
		if items, ok := result.StructuredContent["elements"].([]any); ok {
			elements := []Element{}
			for _, item := range items {
				row, ok := item.(map[string]any)
				if !ok {
					continue
				}
				index, ok := positiveInt(row["element_index"])
				if !ok {
					continue
				}
				element := Element{Index: index, Role: stringField(row, "role"), Label: stringField(row, "label"), ElementToken: stringField(row, "element_token")}
				if frame, ok := row["frame"].(map[string]any); ok {
					values := [4]int{}
					for i, key := range []string{"x", "y", "w", "h"} {
						values[i], _ = intField(frame, key)
					}
					element.Bounds = values
				}
				elements = append(elements, element)
			}
			if len(elements) > 0 {
				return elements, stringField(result.StructuredContent, "window_title")
			}
		}
	}
	text := rawText(result)
	if _, tree, found := strings.Cut(text, "\n"); found {
		text = tree
	}
	elements := []Element{}
	for _, match := range elementLine.FindAllStringSubmatch(text, -1) {
		index, _ := strconv.Atoi(match[1])
		label := ""
		for _, candidate := range match[3:] {
			if candidate != "" && !allDigits(candidate) {
				label = candidate
				break
			}
		}
		elements = append(elements, Element{Index: index, Role: match[2], Label: label})
	}
	title := ""
	if match := regexp.MustCompile(`AXWindow\s+"([^"]+)"`).FindStringSubmatch(text); len(match) == 2 {
		title = match[1]
	}
	return elements, title
}

func actionFromResult(name string, result mcp.CallToolRawResult, deliveryMode string) ActionResult {
	data, _ := rawData(result).(map[string]any)
	structured := result.StructuredContent
	merged := map[string]any{}
	for _, source := range []map[string]any{data, structured} {
		for key, value := range source {
			merged[key] = value
		}
	}
	get := func(key string) any {
		if value, ok := structured[key]; ok {
			return value
		}
		return merged[key]
	}
	action := ActionResult{OK: !result.IsError, Action: name, Meta: merged, DeliveryMode: deliveryMode}
	action.Message, _ = get("message").(string)
	if action.Message == "" {
		if text, ok := rawData(result).(string); ok {
			action.Message = text
		}
	}
	if verified, ok := get("verified").(bool); ok {
		action.Verified = &verified
	}
	action.Effect, _ = get("effect").(string)
	action.Escalation, _ = get("escalation").(map[string]any)
	action.Path, _ = get("path").(string)
	if degraded, ok := get("degraded").(bool); ok {
		action.Degraded = &degraded
	}
	action.Code, _ = get("code").(string)
	if action.Code == "" {
		action.Code, _ = get("reason_code").(string)
	}
	return action
}

var modifierNames = map[string]bool{"cmd": true, "command": true, "shift": true, "option": true, "alt": true, "ctrl": true, "control": true, "fn": true}

func parseKeyCombo(keys string) (string, []string) {
	aliases := map[string]string{"command": "cmd", "alt": "option", "control": "ctrl"}
	modifiers := []string{}
	key := ""
	for _, part := range regexp.MustCompile(`[+\-]`).Split(strings.ToLower(keys), -1) {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if normalized, ok := aliases[part]; ok {
			part = normalized
		}
		if modifierNames[part] {
			modifiers = append(modifiers, part)
		} else {
			key = part
		}
	}
	return key, modifiers
}
