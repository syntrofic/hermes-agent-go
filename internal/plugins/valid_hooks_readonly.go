package plugins

import (
	"fmt"
	"sort"
	"strings"
)

// ValidHooks mirrors hermes_cli.plugins.VALID_HOOKS (v0.23.6).
var ValidHooks = map[string]struct{}{
	"pre_tool_call": {}, "post_tool_call": {}, "transform_terminal_output": {}, "transform_tool_result": {},
	"transform_llm_output": {}, "pre_llm_call": {}, "post_llm_call": {},
	"on_stream_start": {}, "on_stream_delta": {}, "on_stream_end": {}, "on_interim_message": {},
	"pre_verify": {}, "pre_api_request": {}, "post_api_request": {}, "api_request_error": {},
	"pre_auxiliary_call": {}, "post_auxiliary_call": {},
	"transform_api_error_classification": {}, "on_session_start": {}, "on_session_end": {},
	"on_session_finalize": {}, "on_session_reset": {}, "on_session_delete": {},
	"on_session_open": {}, "on_skill_lifecycle": {}, "subagent_start": {}, "subagent_stop": {},
	"pre_gateway_dispatch": {}, "post_gateway_admission": {},
	"agent_loop_stopped": {},
	"pre_approval_request": {}, "post_approval_response": {},
	"on_human_input_request": {}, "on_human_input_resolved": {},
	"on_session_prompt": {}, "on_session_prompt_settled": {},
	"on_room_member_activity": {},
	"pre_command": {}, "post_compaction": {}, "post_curator_run": {},
	"kanban_task_claimed": {}, "kanban_task_completed": {}, "kanban_task_blocked": {},
	"on_kanban_dispatch_tick": {}, "on_kanban_task_updated": {},
	"on_kanban_worker_exited": {}, "on_kanban_worker_spawned": {}, "on_kanban_worker_stale_claim": {},
	"gateway_platform_event": {}, "pre_transcription": {},
}

// IsValidHookName reports whether name is in VALID_HOOKS.
func IsValidHookName(name string) bool {
	_, ok := ValidHooks[name]
	return ok
}

// SortedValidHookNames returns VALID_HOOKS sorted (for warning typography).
func SortedValidHookNames() []string {
	out := make([]string, 0, len(ValidHooks))
	for k := range ValidHooks {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// UnknownCallbackWarning is _track_callback typography for an unknown key.
// kind is typically "hook"; validNames should already be sorted.
func UnknownCallbackWarning(pluginName, kind, key string, validNames []string) string {
	return fmt.Sprintf("Plugin '%s' registered unknown %s '%s' (valid: %s)",
		pluginName, kind, key, strings.Join(validNames, ", "))
}

// UnknownHookWarning is UnknownCallbackWarning for kind=hook using ValidHooks.
func UnknownHookWarning(pluginName, hookName string) string {
	return UnknownCallbackWarning(pluginName, "hook", hookName, SortedValidHookNames())
}

// PluginRegisteredDebug is the debug typography after a successful track.
func PluginRegisteredDebug(pluginName, kind, key string) string {
	return fmt.Sprintf("Plugin %s registered %s: %s", pluginName, kind, key)
}
