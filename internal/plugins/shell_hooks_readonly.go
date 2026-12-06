package plugins

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/argparse"
)

// Shell hook config / evaluate constants (agent.shell_hooks; no spawn).
const (
	DefaultShellHookTimeoutSeconds = 60
	MaxShellHookTimeoutSeconds     = 300
	ShellHookBlockExitCode         = 2
	ShellHookStderrMessageLimit    = 400
)

// ShellUnsupportedHooks is hermes_cli.plugins.SHELL_UNSUPPORTED_HOOKS.
var ShellUnsupportedHooks = map[string]struct{}{
	"transform_api_error_classification": {},
}

// ShellToolEvents is shell_hooks._TOOL_EVENTS (matcher honored).
var ShellToolEvents = map[string]struct{}{
	"pre_tool_call": {}, "post_tool_call": {},
}

// ShellBlockingEvents is shell_hooks._BLOCKING_EVENTS (exit-2 / fail_closed).
var ShellBlockingEvents = map[string]struct{}{
	"pre_tool_call": {},
}

// ShellHookSpec is the fixture-facing subset of agent.shell_hooks.ShellHookSpec.
type ShellHookSpec struct {
	Event      string
	Command    string
	Matcher    string // empty = none
	Timeout    int
	FailClosed bool
	HasMatcher bool
}

// ShellHookEntryWarning is a parse warning typography string (logger.warning shape).
type ShellHookEntryWarning struct {
	Text string
}

// ParseShellHookEntry is shell_hooks._parse_single_entry (fixture; no spawn).
func ParseShellHookEntry(event string, index int, raw any) (spec *ShellHookSpec, warns []string) {
	prefix := fmt.Sprintf("hooks.%s[%d]", event, index)
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, []string{fmt.Sprintf("%s must be a mapping with a 'command' key; got %s", prefix, typeName(raw))}
	}
	command, _ := m["command"].(string)
	if strings.TrimSpace(command) == "" {
		return nil, []string{fmt.Sprintf("%s is missing a non-empty 'command' field", prefix)}
	}
	var matcher any
	if v, exists := m["matcher"]; exists {
		matcher = v
	}
	hasMatcher := false
	matcherStr := ""
	if matcher != nil {
		if s, ok := matcher.(string); ok {
			matcherStr = s
			hasMatcher = true
		} else {
			warns = append(warns, fmt.Sprintf("%s.matcher must be a string regex; ignoring", prefix))
			matcher = nil
		}
	}
	if hasMatcher {
		if _, ok := ShellToolEvents[event]; !ok {
			warns = append(warns, fmt.Sprintf(
				"%s.matcher=%s will be ignored at runtime — the matcher field is only honored for "+
					"pre_tool_call / post_tool_call.  The hook will fire on every %s event.",
				prefix, pyQuote(matcherStr), event))
			hasMatcher = false
			matcherStr = ""
		}
	}
	timeout := DefaultShellHookTimeoutSeconds
	if _, exists := m["timeout"]; exists {
		t, err := toInt(m["timeout"])
		if err != nil {
			warns = append(warns, fmt.Sprintf(
				"%s.timeout must be an int (got %s); using default %ds",
				prefix, pyReprAny(m["timeout"]), DefaultShellHookTimeoutSeconds))
			timeout = DefaultShellHookTimeoutSeconds
		} else {
			timeout = t
		}
	}
	if timeout < 1 {
		warns = append(warns, fmt.Sprintf(
			"%s.timeout must be >=1; using default %ds", prefix, DefaultShellHookTimeoutSeconds))
		timeout = DefaultShellHookTimeoutSeconds
	} else if timeout > MaxShellHookTimeoutSeconds {
		warns = append(warns, fmt.Sprintf(
			"%s.timeout=%ds exceeds max %ds; clamping", prefix, timeout, MaxShellHookTimeoutSeconds))
		timeout = MaxShellHookTimeoutSeconds
	}
	var failClosed any = false
	if v, ok := m["fail_closed"]; ok {
		failClosed = v
	} else if v, ok := m["failClosed"]; ok {
		failClosed = v
	}
	fc, ok := failClosed.(bool)
	if !ok {
		warns = append(warns, fmt.Sprintf(
			"%s.fail_closed must be a boolean (got %s); using default false (fail open)",
			prefix, pyReprAny(failClosed)))
		fc = false
	}
	if fc {
		if _, ok := ShellBlockingEvents[event]; !ok {
			blocking := sortedSetKeys(ShellBlockingEvents)
			warns = append(warns, fmt.Sprintf(
				"%s.fail_closed=true will be ignored at runtime — fail_closed only applies to blocking-capable "+
					"events (%s).  The hook will fail open on %s like any other hook.",
				prefix, strings.Join(blocking, ", "), event))
			fc = false
		}
	}
	return &ShellHookSpec{
		Event: event, Command: strings.TrimSpace(command),
		Matcher: matcherStr, HasMatcher: hasMatcher, Timeout: timeout, FailClosed: fc,
	}, warns
}

// ParseShellHooks is shell_hooks._parse_hooks over a fixture hooks: mapping.
// No consent, allowlist, or spawn.
func ParseShellHooks(hooksCfg any) (specs []ShellHookSpec, complete bool, warns []string) {
	if hooksCfg == nil {
		return nil, true, nil
	}
	m, ok := hooksCfg.(map[string]any)
	if !ok {
		return nil, false, nil
	}
	complete = true
	// Stable event order for determinism (official iterates dict insertion; fixtures use sorted).
	events := make([]string, 0, len(m))
	for k := range m {
		events = append(events, k)
	}
	sort.Strings(events)
	for _, eventName := range events {
		entries := m[eventName]
		if eventName == "output_spill" || eventName == "outbound" {
			continue
		}
		if _, bad := ShellUnsupportedHooks[eventName]; bad {
			warns = append(warns, fmt.Sprintf(
				"hook event %s is Python-plugin-only: shell hooks cannot return its directive, "+
					"so this registration is refused rather than silently ignored", pyQuote(eventName)))
			continue
		}
		if !IsValidHookName(eventName) {
			valid := sortedValidHooks()
			suggestion := argparse.GetCloseMatches(eventName, valid, 1, 0.6)
			if len(suggestion) > 0 {
				warns = append(warns, fmt.Sprintf(
					"unknown hook event %s in hooks: config — did you mean %s?",
					pyQuote(eventName), pyQuote(suggestion[0])))
			} else {
				warns = append(warns, fmt.Sprintf(
					"unknown hook event %s in hooks: config (valid: %s)",
					pyQuote(eventName), strings.Join(valid, ", ")))
			}
			complete = false
			continue
		}
		list, ok := asList(entries)
		if !ok {
			if entries == nil {
				continue
			}
			complete = false
			continue
		}
		for i, raw := range list {
			spec, w := ParseShellHookEntry(eventName, i, raw)
			warns = append(warns, w...)
			if spec == nil {
				complete = false
				continue
			}
			specs = append(specs, *spec)
		}
	}
	return specs, complete, warns
}

// ParseShellHookResponse is shell_hooks._parse_response over fixture stdout (no spawn).
func ParseShellHookResponse(event, stdout string) map[string]any {
	stdout = strings.TrimSpace(stdout)
	if stdout == "" {
		return nil
	}
	var data map[string]any
	if err := json.Unmarshal([]byte(stdout), &data); err != nil {
		return nil
	}
	switch event {
	case "pre_tool_call":
		return ParsePreToolCallShellShape(data)
	case "pre_verify":
		if m := ParsePreVerifyShellShape(data); m != nil {
			out := map[string]any{}
			for k, v := range m {
				out[k] = v
			}
			return out
		}
		return nil
	case "pre_llm_call":
		if m := ParsePreLlmCallShellShape(data); m != nil {
			out := map[string]any{}
			for k, v := range m {
				out[k] = v
			}
			return out
		}
		return nil
	default:
		if ctx, ok := data["context"].(string); ok && strings.TrimSpace(ctx) != "" {
			return map[string]any{"context": ctx}
		}
		return nil
	}
}

// ShellHookSpawnDiag is a fixture stand-in for shell_hooks._spawn result dict.
type ShellHookSpawnDiag struct {
	Error          string
	TimedOut       bool
	ReturnCode     int
	Stdout         string
	Stderr         string
	ElapsedSeconds float64
}

// FailClosedBlockShape is shell_hooks._fail_closed_block.
func FailClosedBlockShape(command, reason string) map[string]any {
	return map[string]any{
		"action":  "block",
		"message": fmt.Sprintf("hook %s failed closed: %s", command, reason),
	}
}

// EvaluateShellHookResult is shell_hooks._evaluate_result over a fixture diag (no spawn).
func EvaluateShellHookResult(spec ShellHookSpec, r ShellHookSpawnDiag) map[string]any {
	_, blockingEvent := ShellBlockingEvents[spec.Event]
	failClosed := spec.FailClosed && blockingEvent
	if r.Error != "" || r.TimedOut {
		if failClosed {
			reason := r.Error
			if reason == "" {
				reason = fmt.Sprintf("timed out after %ds", spec.Timeout)
			}
			return FailClosedBlockShape(spec.Command, reason)
		}
		return nil
	}
	stderr := strings.TrimSpace(r.Stderr)
	if r.ReturnCode == ShellHookBlockExitCode && blockingEvent {
		parsed := ParseShellHookResponse(spec.Event, r.Stdout)
		if parsed != nil {
			if a, _ := parsed["action"].(string); a == "block" {
				return parsed
			}
		}
		message := stderr
		if len(message) > ShellHookStderrMessageLimit {
			message = message[:ShellHookStderrMessageLimit]
		}
		if message == "" {
			message = DefaultShellHookBlockMessage
		}
		return map[string]any{"action": "block", "message": message}
	}
	stdout := strings.TrimSpace(r.Stdout)
	parsed := ParseShellHookResponse(spec.Event, stdout)
	if parsed == nil && failClosed && r.ReturnCode != 0 {
		return FailClosedBlockShape(spec.Command, fmt.Sprintf("hook exited %d with no directive", r.ReturnCode))
	}
	if parsed == nil && failClosed && stdout != "" && !isJSONObject(stdout) {
		return FailClosedBlockShape(spec.Command, "unparseable stdout (expected a JSON object)")
	}
	return parsed
}

// ApprovalGateResult is a fixture stand-in for approval.gate.request_tool_approval.
type ApprovalGateResult struct {
	Errored  bool
	Approved bool
	Message  string
}

// ResolveBlockFromDirective is _resolve_block_from_details with a fixture gate
// result (no live approval UI / no request_tool_approval).
func ResolveBlockFromDirective(d PreToolCallDirective, toolName string, gate *ApprovalGateResult) *string {
	if d.Action == "block" {
		msg := d.Message
		return &msg
	}
	if d.Action != "approve" {
		return nil
	}
	if gate == nil || gate.Errored {
		msg := fmt.Sprintf("BLOCKED: plugin approval gate failed for %s", toolName)
		return &msg
	}
	if !gate.Approved {
		msg := gate.Message
		if msg == "" {
			msg = fmt.Sprintf("BLOCKED: plugin approval required for %s", toolName)
		}
		return &msg
	}
	return nil
}

// BackCompatDirectiveTuple is get_pre_tool_call_directive shape over a fixture directive.
func BackCompatDirectiveTuple(d PreToolCallDirective) (action, message string, hasAction bool) {
	if d.Action == "" {
		return "", d.Message, false
	}
	return d.Action, d.Message, true
}

// BlockMessageOnly is get_pre_tool_call_block_message over a fixture directive.
func BlockMessageOnly(d PreToolCallDirective) *string {
	if d.Action == "block" {
		msg := d.Message
		return &msg
	}
	return nil
}

func typeName(v any) string {
	if v == nil {
		return "NoneType"
	}
	switch v.(type) {
	case string:
		return "str"
	case bool:
		return "bool"
	case int, int64, float64:
		return "int"
	case []any:
		return "list"
	case map[string]any:
		return "dict"
	default:
		return fmt.Sprintf("%T", v)
	}
}

func toInt(v any) (int, error) {
	switch x := v.(type) {
	case int:
		return x, nil
	case int64:
		return int(x), nil
	case float64:
		if x == float64(int(x)) {
			return int(x), nil
		}
		return 0, fmt.Errorf("float")
	case string:
		return strconv.Atoi(x)
	default:
		return 0, fmt.Errorf("bad")
	}
}

func pyReprAny(v any) string {
	switch x := v.(type) {
	case nil:
		return "None"
	case string:
		return pyQuote(x)
	case bool:
		if x {
			return "True"
		}
		return "False"
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	default:
		return pyQuote(fmt.Sprint(v))
	}
}

func sortedSetKeys(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedValidHooks() []string {
	out := make([]string, 0, len(ValidHooks))
	for k := range ValidHooks {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func asList(v any) ([]any, bool) {
	switch x := v.(type) {
	case []any:
		return x, true
	case nil:
		return nil, true
	default:
		return nil, false
	}
}

func isJSONObject(text string) bool {
	var v any
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		return false
	}
	_, ok := v.(map[string]any)
	return ok
}
