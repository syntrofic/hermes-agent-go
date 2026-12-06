package plugins

import (
	"fmt"
	"sort"
	"strings"
)

// HookCallIdentityFields mirrors _HOOK_CALL_IDENTITY_FIELDS.
var HookCallIdentityFields = map[string][]string{
	"pre_command":     {"session_key"},
	"post_compaction": {"session_id"},
	"on_session_open": {"session_id"},
}

// DefaultHookCallIdentityFields is used when hook_name is not in the map.
var DefaultHookCallIdentityFields = []string{"tool_call_id", "turn_id"}

// HookTimeoutBoundedHooks mirrors _HOOK_TIMEOUT_BOUNDED_HOOKS.
var HookTimeoutBoundedHooks = map[string]struct{}{
	"post_tool_call": {}, "transform_terminal_output": {}, "transform_tool_result": {},
	"transform_llm_output": {}, "pre_llm_call": {}, "post_llm_call": {},
	"pre_api_request": {}, "post_api_request": {}, "api_request_error": {},
	"pre_auxiliary_call": {}, "post_auxiliary_call": {}, "pre_verify": {},
	"on_session_start": {}, "on_session_end": {}, "on_session_open": {},
	"post_gateway_admission": {}, "pre_command": {}, "post_compaction": {},
}

// HookTimeoutFailClosedHooks mirrors _HOOK_TIMEOUT_FAIL_CLOSED_HOOKS.
var HookTimeoutFailClosedHooks = map[string]struct{}{
	"pre_tool_call": {},
}

// HookCallerThreadHooks mirrors _HOOK_CALLER_THREAD_HOOKS.
var HookCallerThreadHooks = map[string]struct{}{
	"subagent_stop": {},
}

// PreToolCallTimeoutBlockMessage is official _PRE_TOOL_CALL_TIMEOUT_BLOCK_MESSAGE.
const PreToolCallTimeoutBlockMessage = "pre_tool_call plugin callback timed out or is still running"

// HookCallIdentity is official _hook_call_identity over a fixture kwargs map.
func HookCallIdentity(kwargs map[string]any, hookName string) (string, bool) {
	fields := HookCallIdentityFields[hookName]
	if fields == nil {
		fields = DefaultHookCallIdentityFields
	}
	for _, field := range fields {
		v, ok := kwargs[field]
		if !ok {
			continue
		}
		s, ok := v.(string)
		if ok && s != "" {
			return s, true
		}
	}
	return "", false
}

// HookUsesCallbackTimeout is official _hook_uses_callback_timeout.
func HookUsesCallbackTimeout(hookName string, timeout float64) bool {
	if timeout <= 0 {
		return false
	}
	if _, ok := HookCallerThreadHooks[hookName]; ok {
		return false
	}
	if _, ok := HookTimeoutBoundedHooks[hookName]; ok {
		return true
	}
	_, failClosed := HookTimeoutFailClosedHooks[hookName]
	return failClosed
}

// HookFailureKey is the dedupe key for _report_hook_failure
// (hook, module, qualname, exc_type, truncated message).
type HookFailureKey struct {
	HookName  string
	Module    string
	QualName  string
	ExcType   string
	ExcText   string // already truncated to 200
}

// MakeHookFailureKey builds the official key; excText is truncated to 200.
func MakeHookFailureKey(hookName, module, qualName, excType, excText string) HookFailureKey {
	if len(excText) > 200 {
		excText = excText[:200]
	}
	return HookFailureKey{
		HookName: hookName,
		Module:   module,
		QualName: qualName,
		ExcType:  excType,
		ExcText:  excText,
	}
}

// ShouldReportHookFailure returns true on first sight of key (and records it);
// false on repeats. Fixture set only — no logger.
func ShouldReportHookFailure(reported map[HookFailureKey]struct{}, key HookFailureKey) bool {
	if reported == nil {
		return true
	}
	if _, ok := reported[key]; ok {
		return false
	}
	reported[key] = struct{}{}
	return true
}

// HookFailureWarning is the first-report WARNING typography.
func HookFailureWarning(surface, hookName, callbackName, excText string, kwargsKeys []string) string {
	fields := "no fields"
	if len(kwargsKeys) > 0 {
		keys := append([]string{}, kwargsKeys...)
		sort.Strings(keys)
		fields = strings.Join(keys, ", ")
	}
	return fmt.Sprintf(
		"%s '%s' callback %s raised: %s (%s provides: %s; identical failures are logged at DEBUG from now on)",
		surface, hookName, callbackName, excText, strings.ToLower(surface), fields)
}

// HookFailureAgainDebug is the repeat DEBUG typography.
func HookFailureAgainDebug(surface, hookName, callbackName, excText string) string {
	return fmt.Sprintf("%s '%s' callback %s raised again: %s",
		surface, hookName, callbackName, excText)
}

// PolicyErrorBlockDirective is official _policy_error_block_directive message shape.
func PolicyErrorBlockMessage(hookName, callbackName, excType, excText string) string {
	if len(excText) > 200 {
		excText = excText[:200]
	}
	return fmt.Sprintf("%s plugin callback %s raised %s: %s",
		hookName, callbackName, excType, excText)
}

// AutomationBlueprintRejectedWarning is register_automation_blueprint reject typography.
func AutomationBlueprintRejectedWarning(pluginName, key, errText string) string {
	return fmt.Sprintf("Plugin '%s' automation blueprint %s rejected: %s",
		pluginName, pyQuote(key), errText)
}

// AutomationBlueprintAlreadyRegisteredWarning is the duplicate-key warning.
func AutomationBlueprintAlreadyRegisteredWarning(pluginName, blueprintKey string) string {
	return fmt.Sprintf("Plugin '%s' automation blueprint %s is already registered",
		pluginName, pyQuote(blueprintKey))
}
