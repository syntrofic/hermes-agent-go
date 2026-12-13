package tuigateway

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/approvals"
	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

const (
	tourTimeout  = 45 * time.Second
	tourProbe    = 10 * time.Second
	previewAct   = 45 * time.Second
	previewProbe = 10 * time.Second
	previewRetry = 30 * time.Second
)

var previewBridgeUnavailable = gatewayPassthroughJSON(`{"success":false,"error":"No Hermes Desktop window answered the preview action request. The drive_preview / annotate_preview bridge is served by the desktop app's renderer, which updates separately from this backend, so an app build older than the tool has nothing listening. Update the Hermes Desktop app, open a page with open_preview, and try again in this session after a short cooldown."}`)
var tourBridgeUnavailable = gatewayPassthroughJSON(`{"success":false,"error":"No Hermes Desktop window answered the tour request. The tour is driven by the desktop app's renderer, which updates separately from this backend, so an app build older than the tour tool has nothing listening. Update the Hermes Desktop app and start a new session. Do not retry tour in this session."}`)

type desktopBridge struct {
	transport *transport
	session   *liveSession
	runtimeID string
	sessionID string
	profile   string
	config    sync.Once
	display   map[string]any
}

func newDesktopBridge(conn Conn, session *liveSession) *desktopBridge {
	transport := conn.transport
	if transport == nil && session != nil {
		liveMu.Lock()
		transport = session.desktopTransport
		liveMu.Unlock()
	}
	return &desktopBridge{transport: transport, session: session,
		runtimeID: session.RuntimeID, sessionID: session.SessionKey, profile: session.ProfileHome}
}

func (d *desktopBridge) configOnce() {
	d.config.Do(func() {
		d.display = map[string]any{}
		path := filepath.Join(d.profile, "config.yaml")
		if d.profile == "" {
			path = filepath.Join(home.Dir(), "config.yaml")
		}
		if cfg, err := config.Load(path); err == nil {
			if display, ok := cfg.M["display"].(*pyval.Map); ok {
				d.display = display.M
			}
		}
	})
}

func (d *desktopBridge) DesktopEnabled(setting string, fallback bool) bool {
	d.configOnce()
	value, ok := d.display[setting]
	if !ok {
		return fallback
	}
	return truthy(value)
}

func (d *desktopBridge) ask(ctx context.Context, method string, params map[string]any, timeout time.Duration) (string, bool) {
	result, ok := d.transport.sendServerRequest(ctx, method, d.runtimeID, params, timeout)
	if !ok || result == nil {
		return "", false
	}
	if value, ok := result["value"].(string); ok {
		return value, true
	}
	encoded, err := json.Marshal(result["value"])
	if err != nil {
		return "", false
	}
	return string(encoded), true
}

func (d *desktopBridge) CloseTerminal(processID string) string {
	if d.transport == nil || d.transport.peer == nil {
		return gatewayJSON(map[string]any{"status": "error", "error": "close_terminal is only available in the Hermes desktop app."})
	}
	if err := d.transport.peer.send(map[string]any{"jsonrpc": "2.0", "method": "event", "params": map[string]any{
		"session_id": d.runtimeID, "type": "terminal.close", "payload": map[string]any{"process_id": processID},
	}}); err != nil {
		return gatewayJSON(map[string]any{"status": "error", "error": err.Error()})
	}
	return gatewayJSON(map[string]any{"status": "ok", "closed": processID,
		"note": "Closed the read-only terminal tab. The process was not killed; its output remains available and the user can reopen the tab from the status stack."})
}

func (d *desktopBridge) ReadTerminal(startLine, count *int) string {
	return d.readPane(d.transport.ctx, "terminal.read", startLine, count, 30*time.Second,
		"No in-app terminal answered: nothing is open, or the bridge timed out. If the terminal pane IS open, the desktop app may be older than this backend — update it and retry.")
}

func (d *desktopBridge) FocusPane(pane string) string {
	if d.transport == nil || d.transport.peer == nil {
		return gatewayJSON(map[string]any{"error": "Pane focus is only available in the Hermes desktop app."})
	}
	if err := d.transport.peer.send(map[string]any{"jsonrpc": "2.0", "method": "event", "params": map[string]any{
		"session_id": d.runtimeID, "type": "pane.reveal", "payload": map[string]any{"pane": pane},
	}}); err != nil {
		return gatewayJSON(map[string]any{"error": "Failed to focus the " + pane + " pane: " + err.Error()})
	}
	return gatewayJSON(map[string]any{"success": true, "pane": pane})
}

func (d *desktopBridge) ReadWindowBelow(startLine, count *int) string {
	return d.readPane(d.transport.ctx, "window.read", nil, nil, 30*time.Second,
		"No Hermes Desktop window answered the window request. Open this chat in the Desktop app and retry.")
}

func (d *desktopBridge) readPane(ctx context.Context, method string, start, count *int, timeout time.Duration, emptyError string) string {
	return d.readPanePassthrough(ctx, method, start, count, timeout, emptyError)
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

func (d *desktopBridge) previewRead(ctx context.Context, start, count *int) string {
	raw, ok := d.readPaneRaw(ctx, "preview.read", start, count, 45*time.Second,
		"No preview tab answered: no page is loaded (call open_preview first), or the bridge timed out. If the pane IS open, the desktop app may be older than this backend — update it and retry.")
	if !ok || raw == "" {
		return raw
	}
	return redact.RedactPreviewJSON(d.profile, gatewayPassthroughJSON(raw))
}

func (d *desktopBridge) readPaneRaw(ctx context.Context, method string, start, count *int, timeout time.Duration, emptyError string) (string, bool) {
	params := map[string]any{}
	if start != nil {
		params["start"] = *start
	}
	if count != nil {
		params["count"] = *count
	}
	raw, ok := d.ask(ctx, method, params, timeout)
	if !ok || raw == "" {
		return gatewayJSON(map[string]any{"error": emptyError}), false
	}
	return raw, true
}

func (d *desktopBridge) readPanePassthrough(ctx context.Context, method string, start, count *int, timeout time.Duration, emptyError string) string {
	raw, ok := d.readPaneRaw(ctx, method, start, count, timeout, emptyError)
	if !ok {
		return raw
	}
	return gatewayPassthroughJSON(raw)
}

func (d *desktopBridge) DesktopPreview(action string, args map[string]any) string {
	switch action {
	case "read":
		if d.transport == nil || d.transport.peer == nil {
			return gatewayJSON(map[string]any{"error": "read_preview is only available in the Hermes desktop app."})
		}
		start, startOK := optionalPreviewInt(args, "start", 0)
		count, countOK := optionalPreviewInt(args, "count", 1)
		if !startOK || !countOK {
			return gatewayJSON(map[string]any{"error": "start and count must be integers."})
		}
		var startPtr, countPtr *int
		if args["start"] != nil {
			startPtr = &start
		}
		if args["count"] != nil {
			countPtr = &count
		}
		return d.previewRead(d.transport.ctx, startPtr, countPtr)
	case "open", "close":
		target := tools.NormalizePreviewTarget(gatewayArgString(args, "url", ""))
		if action == "open" {
			if target == "" {
				return gatewayJSON(map[string]any{"error": "url is required — a web URL (https://…), a localhost dev server, or a file path to show in the preview pane."})
			}
			if st, err := os.Stat(tools.PreviewLocalPath(target)); err == nil && st.IsDir() {
				return gatewayJSON(map[string]any{"error": "directories are not previewable — pass a file path or a URL. " + target + " is a directory."})
			}
		}
		if d.transport == nil || d.transport.peer == nil {
			return gatewayJSON(map[string]any{"error": "The preview pane is only available in the Hermes desktop app."})
		}
		label := strings.TrimSpace(gatewayArgString(args, "label", ""))
		payload := map[string]any{"url": target}
		if action == "open" {
			payload["label"] = label
		}
		if err := d.transport.peer.send(map[string]any{"jsonrpc": "2.0", "method": "event", "params": map[string]any{
			"session_id": d.runtimeID, "type": "preview." + action, "payload": payload,
		}}); err != nil {
			return gatewayJSON(map[string]any{"error": "Failed to " + action + " the preview pane: " + err.Error()})
		}
		if action == "close" {
			closed := target
			if closed == "" {
				closed = "all"
			}
			return gatewayJSON(map[string]any{"success": true, "closed": closed})
		}
		return gatewayJSON(map[string]any{"success": true, "url": target, "label": label})
	}
	return gatewayJSON(map[string]any{"error": "action must be one of: open, close, read."})
}

func (d *desktopBridge) previewAction(ctx context.Context, payload map[string]any) string {
	liveMu.Lock()
	var state string
	var retryAt time.Time
	reprobe := false
	if d.session != nil {
		state = d.session.previewBridge
		retryAt = d.session.previewRetryAt
	}
	if state == "unanswered" {
		if time.Now().Before(retryAt) {
			liveMu.Unlock()
			return previewBridgeUnavailable
		}
		if d.session != nil {
			if d.session.previewReprobe {
				liveMu.Unlock()
				return previewBridgeUnavailable
			}
			d.session.previewReprobe = true
			reprobe = true
		}
	}
	liveMu.Unlock()
	timeout := previewProbe
	if state == "answered" {
		timeout = previewAct
	}
	raw, ok := d.ask(ctx, "preview.act", payload, timeout)
	if reprobe && d.session != nil {
		liveMu.Lock()
		d.session.previewReprobe = false
		liveMu.Unlock()
	}
	if ok && raw != "" {
		if d.session != nil {
			liveMu.Lock()
			d.session.previewBridge = "answered"
			liveMu.Unlock()
		}
		return raw
	}
	if ctx.Err() != nil {
		return previewBridgeUnavailable
	}
	if d.session != nil {
		liveMu.Lock()
		if d.session.previewBridge != "answered" {
			d.session.previewBridge = "unanswered"
			d.session.previewRetryAt = time.Now().Add(previewRetry)
		}
		liveMu.Unlock()
	}
	return previewBridgeUnavailable
}

func (d *desktopBridge) DrivePreview(payload map[string]any) string {
	return d.previewAction(d.transport.ctx, payload)
}

func (d *desktopBridge) AnnotatePreview(payload map[string]any) string {
	return d.previewAction(d.transport.ctx, payload)
}

func (d *desktopBridge) GUITour(payload map[string]any) string {
	liveMu.Lock()
	state := ""
	if d.session != nil {
		state = d.session.tourBridge
	}
	liveMu.Unlock()
	if state == "unanswered" {
		return tourBridgeUnavailable
	}
	timeout := tourProbe
	if state == "answered" {
		timeout = tourTimeout
	}
	raw, ok := d.ask(d.transport.ctx, "tour", payload, timeout)
	if ok && raw != "" {
		if d.session != nil {
			liveMu.Lock()
			d.session.tourBridge = "answered"
			liveMu.Unlock()
		}
		return raw
	}
	if d.transport.ctx.Err() != nil {
		return tourBridgeUnavailable
	}
	if d.session != nil && state != "answered" {
		liveMu.Lock()
		d.session.tourBridge = "unanswered"
		liveMu.Unlock()
	}
	return tourBridgeUnavailable
}

// VaultPrompt asks the renderer for a masked credential without exposing the
// answer to the model or the event stream.
func (d *desktopBridge) VaultPrompt(method string, params map[string]any) (map[string]any, bool) {
	if d.transport == nil {
		return nil, false
	}
	timeout := 180 * time.Second
	if method == "vault.unlock_prompt" {
		timeout = 120 * time.Second
	}
	result, ok := d.transport.sendServerRequest(d.transport.ctx, method, d.runtimeID, params, timeout)
	if !ok {
		return nil, false
	}
	value := result["value"]
	if text, ok := value.(string); ok {
		var decoded any
		if json.Unmarshal([]byte(text), &decoded) == nil {
			value = decoded
		}
	}
	if object, ok := value.(map[string]any); ok {
		out := map[string]any{}
		for key, item := range object {
			out[key] = item
		}
		return out, true
	}
	if text, ok := value.(string); ok {
		if method == "vault.unlock_prompt" {
			return map[string]any{"password": text}, true
		}
		return map[string]any{"code": text}, true
	}
	return nil, false
}

// VaultApproval sends the same consent card used by the official elicitation
// path. A timeout is unanswered, not a user refusal.
func (d *desktopBridge) VaultApproval(title, description string) (bool, bool) {
	return d.approval(title, description, "mcp_elicitation", false, "vault-payment")
}

// ComputerApproval asks for consent before a computer_use action. The scope
// key separates foreground focus changes from background desktop actions.
// A timeout, cancellation or missing renderer is unanswered, not a refusal.
func (d *desktopBridge) ComputerApproval(pattern, title, description string) (string, bool) {
	if strings.TrimSpace(pattern) == "" || d.transport == nil {
		return "", false
	}
	profile, sessionID := d.profile, d.sessionID
	if profile == "" {
		profile = home.Dir()
	}
	if sessionID == "" {
		sessionID = d.runtimeID
	}
	snapshot := approvals.RequestSnapshot(approvals.Request{
		Command: title, Description: description, PatternKey: pattern,
		PatternKeys: []string{pattern}, AllowSession: true, AllowPermanent: true,
		ToolName: "computer_use", Surface: "computer-use",
	})
	choice, _ := d.requestApproval(profile, sessionID, snapshot)
	return choice, choice != ""
}

// CommandApproval uses the same queue-backed card for terminal commands and
// protected writes, with the pattern key providing the consent scope.
func (d *desktopBridge) CommandApproval(pattern, title, description string) (string, bool) {
	if strings.TrimSpace(pattern) == "" || d.transport == nil {
		return "", false
	}
	profile, sessionID := d.profile, d.sessionID
	if profile == "" {
		profile = home.Dir()
	}
	if sessionID == "" {
		sessionID = d.runtimeID
	}
	snapshot := approvals.RequestSnapshot(approvals.Request{
		Command: title, Description: description, PatternKey: pattern,
		PatternKeys: []string{pattern}, AllowSession: true, AllowPermanent: true,
		ToolName: "terminal", Surface: "gateway",
	})
	choice, _ := d.requestApproval(profile, sessionID, snapshot)
	return choice, choice != ""
}

func (d *desktopBridge) approval(title, description, pattern string, scoped bool, surface string) (bool, bool) {
	if d.transport == nil {
		return false, false
	}
	profile, sessionID := d.profile, d.sessionID
	if profile == "" {
		profile = home.Dir()
	}
	if sessionID == "" {
		sessionID = d.runtimeID
	}
	snapshot := approvals.RequestSnapshot(approvals.Request{
		Command: title, Description: description, PatternKey: pattern,
		PatternKeys: []string{pattern}, AllowSession: scoped, AllowPermanent: scoped,
		Surface: surface,
	})
	choice, _ := d.requestApproval(profile, sessionID, snapshot)
	return choice != "" && choice != "deny", choice != ""
}

// requestApproval keeps the queue entry authoritative. A renderer response,
// an approval.respond RPC and session teardown all settle the same request.
func (d *desktopBridge) requestApproval(profile, sessionID string, snapshot approvals.Snapshot) (string, bool) {
	entry := approvals.Enqueue(profile, sessionID, snapshot.Request)
	snapshot = entry.Snapshot()
	defer approvals.Withdraw(profile, sessionID, entry.RequestID())
	result, ok := d.transport.sendServerRequestHook(d.transport.ctx, "approval", d.runtimeID, approvalRequestParams(snapshot), 300*time.Second, func(serverRequestID string) bool {
		entry.SetSettle(func(reason string) { cancelServerRequestID(serverRequestID, reason) })
		if _, answered := entry.Result(); answered {
			serverReqMu.Lock()
			req := serverReqs[serverRequestID]
			if req != nil {
				delete(serverReqs, serverRequestID)
				req.settled = true
				close(req.done)
			}
			serverReqMu.Unlock()
			return false
		}
		return true
	})
	if ok {
		choice := strings.TrimSpace(strings.ToLower(strOrEmpty(result["choice"])))
		if nested, value := result["value"].(map[string]any); value && choice == "" {
			choice = strings.TrimSpace(strings.ToLower(strOrEmpty(nested["choice"])))
		}
		if choice == "" {
			if value, text := result["value"].(string); text {
				choice = strings.TrimSpace(strings.ToLower(value))
			}
		}
		if choice == "accept" {
			choice = "once"
		}
		if approvalChoiceOffered(snapshot, choice) {
			approvals.Resolve(profile, sessionID, choice, entry.RequestID(), boolParam(result["all"]), strOrEmpty(result["reason"]))
		}
	}
	decision, err := entry.Wait(d.transport.ctx, 350*time.Millisecond)
	if err == nil {
		choice := decision.Choice
		if choice == "approved" || choice == "allow" {
			choice = "once"
		}
		return choice, decision.Answered
	}
	if decision, answered := entry.Result(); answered {
		return decision.Choice, true
	}
	return "", false
}

func approvalRequestParams(snapshot approvals.Snapshot) map[string]any {
	redactField := func(value string) string { return redact.Force(value) }
	patternKeys := make([]string, len(snapshot.PatternKeys))
	for i, key := range snapshot.PatternKeys {
		patternKeys[i] = redactField(key)
	}
	params := map[string]any{
		"request_id": snapshot.RequestID, "command": redactField(snapshot.Command),
		"description": redactField(snapshot.Description), "pattern_key": redactField(snapshot.PatternKey),
		"pattern_keys": patternKeys, "allow_session": snapshot.AllowSession,
		"allow_permanent": snapshot.AllowPermanent, "smart_denied": snapshot.SmartDenied,
		"choices": snapshot.Choices, "surface": snapshot.Surface,
	}
	if snapshot.ToolName != "" {
		params["tool_name"] = snapshot.ToolName
	}
	for key, value := range map[string]string{
		"kind": snapshot.Kind, "path": snapshot.Path, "access": snapshot.Access,
		"host": snapshot.Host, "label": snapshot.Label, "risk": snapshot.Risk,
	} {
		if value != "" {
			params[key] = redactField(value)
		}
	}
	return params
}

func approvalChoiceOffered(snapshot approvals.Snapshot, choice string) bool {
	if choice == "approved" || choice == "allow" {
		choice = "once"
	}
	for _, offered := range snapshot.Choices {
		if offered == choice {
			return true
		}
	}
	return false
}

func (d *desktopBridge) ShowTip(payload map[string]any) error {
	if d.transport == nil || d.transport.peer == nil {
		return fmt.Errorf("tip is only available in the Hermes desktop app.")
	}
	return d.transport.peer.send(map[string]any{"jsonrpc": "2.0", "method": "event", "params": map[string]any{
		"session_id": d.runtimeID, "type": "tip.show", "payload": payload,
	}})
}

func (d *desktopBridge) SetTheme(payload map[string]any) map[string]any {
	started := time.Now()
	if _, picker := payload["picker"]; picker {
		result, ok := d.transport.sendServerRequest(d.transport.ctx, "theme.pick", d.runtimeID, payload, 300*time.Second)
		if !ok {
			if time.Since(started) >= 300*time.Second {
				return map[string]any{"timed_out": true}
			}
			return map[string]any{"cancelled": true}
		}
		if picked, ok := result["picked"].(map[string]any); ok {
			return map[string]any{"success": true, "picked": picked}
		}
		if said := strings.TrimSpace(gatewayArgString(result, "said", "")); said != "" {
			return map[string]any{"said": said}
		}
		return map[string]any{"cancelled": true}
	}
	raw, ok := d.ask(d.transport.ctx, "theme.apply", payload, 15*time.Second)
	if !ok || raw == "" {
		return map[string]any{"success": false, "error": "No Hermes Desktop window answered the theme request."}
	}
	var result map[string]any
	if json.Unmarshal([]byte(raw), &result) == nil && result != nil {
		return result
	}
	return map[string]any{"success": false, "error": raw}
}

func (d *desktopBridge) ReactToMessage(payload map[string]any) error {
	if d.transport == nil || d.transport.peer == nil {
		return fmt.Errorf("no desktop bridge")
	}
	sid := d.sessionID
	if sid == "" {
		sid = d.runtimeID
	}
	return d.transport.peer.send(map[string]any{"jsonrpc": "2.0", "method": "event", "params": map[string]any{
		"session_id": sid, "type": "message.reaction", "payload": payload,
	}})
}

func optionalPreviewInt(args map[string]any, key string, floor int) (int, bool) {
	if args[key] == nil {
		return floor, true
	}
	value, ok := tools.PythonInt(args[key])
	if !ok {
		return 0, false
	}
	if value < floor {
		return floor, true
	}
	return value, true
}

// Compile-time checks keep the bridge's tool contract explicit.
var _ tools.DesktopUI = (*desktopBridge)(nil)

func gatewayJSON(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "{}"
	}
	return string(encoded)
}

func gatewayArgString(args map[string]any, key, fallback string) string {
	if value, ok := args[key]; ok && value != nil {
		if text, ok := value.(string); ok {
			return text
		}
		return fmt.Sprint(value)
	}
	return fallback
}
