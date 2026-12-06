package plugins

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// TopLevelShellPayloadKeys is shell_hooks._TOP_LEVEL_PAYLOAD_KEYS.
var TopLevelShellPayloadKeys = map[string]struct{}{
	"tool_name": {}, "args": {}, "session_id": {}, "parent_session_id": {},
}

// ShellPayloadOpts supplies fire-time fixture values (no Path.cwd / profile lookup).
type ShellPayloadOpts struct {
	Cwd          string
	Profile      string
	KanbanTaskID any // nil → null in JSON via default=str path; use "" or string
}

// ShellPayloadFields is shell_hooks._payload_fields over fixture kwargs + opts.
// Key order matches the official wire dict. No spawn / no profile lookup.
func ShellPayloadFields(kwargs map[string]any, opts ShellPayloadOpts) map[string]any {
	extra := map[string]any{}
	for k, v := range kwargs {
		if _, top := TopLevelShellPayloadKeys[k]; top {
			continue
		}
		extra[k] = v
	}
	extra["kanban_task_id"] = opts.KanbanTaskID

	var toolInput any
	if args, ok := kwargs["args"].(map[string]any); ok {
		toolInput = args
	} else {
		toolInput = nil
	}
	sessionID := ""
	if s, ok := kwargs["session_id"].(string); ok && s != "" {
		sessionID = s
	} else if s, ok := kwargs["parent_session_id"].(string); ok {
		sessionID = s
	}
	return map[string]any{
		"tool_name":  kwargs["tool_name"],
		"tool_input": toolInput,
		"session_id": sessionID,
		"cwd":        opts.Cwd,
		"profile":    opts.Profile,
		"extra":      extra,
	}
}

// SerializeShellPayload is shell_hooks._serialize_payload (fixture kwargs; no spawn).
func SerializeShellPayload(event string, kwargs map[string]any, opts ShellPayloadOpts) (string, error) {
	payload := map[string]any{"hook_event_name": event}
	for k, v := range ShellPayloadFields(kwargs, opts) {
		payload[k] = v
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// CompileToolMatcher compiles a shell-hook / outbound matcher; on invalid regex
// returns compiled=nil and the official warning typography (literal fallback).
func CompileToolMatcher(kind, matcher string) (compiled *regexp.Regexp, normalized string, warn string) {
	normalized = strings.TrimSpace(matcher)
	if normalized == "" {
		return nil, "", ""
	}
	// Python re.fullmatch: anchor the pattern.
	re, err := regexp.Compile(`\A(?:` + normalized + `)\z`)
	if err != nil {
		warn = fmt.Sprintf(
			"%s matcher %s is invalid (%s) — treating as literal equality",
			kind, pyQuote(normalized), err.Error())
		return nil, normalized, warn
	}
	return re, normalized, ""
}

// MatchesTool is _ToolMatcherMixin.matches_tool (fixture matcher state).
// compiled must come from CompileToolMatcher (Python re.fullmatch semantics).
func MatchesTool(matcher string, compiled *regexp.Regexp, toolName *string) bool {
	if strings.TrimSpace(matcher) == "" {
		return true
	}
	if toolName == nil {
		return false
	}
	if compiled == nil {
		return *toolName == matcher
	}
	loc := compiled.FindStringIndex(*toolName)
	return loc != nil && loc[0] == 0 && loc[1] == len(*toolName)
}

// ShellHookRegistrationKey is shell_hooks._key (home, event, matcher|nil, command).
func ShellHookRegistrationKey(homeKey string, spec ShellHookSpec) [4]string {
	matcher := ""
	if spec.HasMatcher {
		matcher = spec.Matcher
	}
	return [4]string{homeKey, spec.Event, matcher, spec.Command}
}

// ShellHookEntryMatches is shell_hooks._entry_matches.
// event == nil means match command only (revoke-all-for-command).
func ShellHookEntryMatches(e any, event *string, command string) bool {
	m, ok := e.(map[string]any)
	if !ok {
		return false
	}
	cmd, _ := m["command"].(string)
	if cmd != command {
		return false
	}
	if event == nil {
		return true
	}
	ev, _ := m["event"].(string)
	return ev == *event
}

// ApprovedPairs is shell_hooks._approved_pairs over a fixture approvals list.
func ApprovedPairs(approvals []any) map[[2]string]struct{} {
	out := map[[2]string]struct{}{}
	for _, e := range approvals {
		m, ok := e.(map[string]any)
		if !ok {
			continue
		}
		ev, ok1 := m["event"].(string)
		cmd, ok2 := m["command"].(string)
		if ok1 && ok2 {
			out[[2]string{ev, cmd}] = struct{}{}
		}
	}
	return out
}

// ConsentPairKey is the (event, command) allowlist pair.
func ConsentPairKey(spec ShellHookSpec) [2]string {
	return [2]string{spec.Event, spec.Command}
}

// IsAllowlistedConsented is the allowlist-hit branch of _consented (no prompt / no record).
func IsAllowlistedConsented(spec ShellHookSpec, allowed map[[2]string]struct{}) bool {
	_, ok := allowed[ConsentPairKey(spec)]
	return ok
}

// ResolveEffectiveAccept is shell_hooks._resolve_effective_accept over fixture flags
// (no live env / no process-global accept). cfg hooks_auto_accept bool|truthy-str.
func ResolveEffectiveAccept(cfg map[string]any, acceptHooksArg, processAccept, hermesAcceptEnv bool) bool {
	if acceptHooksArg || processAccept || hermesAcceptEnv {
		return true
	}
	if cfg == nil {
		return false
	}
	cfgVal, ok := cfg["hooks_auto_accept"]
	if !ok {
		return false
	}
	if b, ok := cfgVal.(bool); ok {
		return b
	}
	if s, ok := cfgVal.(string); ok {
		switch strings.TrimSpace(strings.ToLower(s)) {
		case "1", "true", "yes", "on":
			return true
		}
	}
	return false
}

// ParseAllowlistFixture parses allowlist JSON bytes like _read_allowlist (no disk write).
// Returns approvals list + readable flag.
func ParseAllowlistFixture(raw []byte) (approvals []any, readable bool) {
	if len(raw) == 0 {
		return []any{}, true // treat empty as missing → readable skeleton
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return []any{}, false
	}
	m, ok := v.(map[string]any)
	if !ok {
		return []any{}, false
	}
	ap, ok := m["approvals"].([]any)
	if !ok {
		return []any{}, false
	}
	return ap, true
}

// InvalidMatcherWarningKind is the default _MATCHER_KIND for shell hooks.
const InvalidMatcherWarningKind = "shell hook"
