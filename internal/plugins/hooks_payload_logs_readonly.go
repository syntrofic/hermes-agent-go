package plugins

import (
	"fmt"
	"sort"
	"strings"
)

// AllowlistFilename is agent.shell_hooks.ALLOWLIST_FILENAME.
const AllowlistFilename = "shell-hooks-allowlist.json"

// ExplicitDefaultHookTestPayloadEvents are events with a dedicated _DEFAULT_PAYLOADS entry.
var ExplicitDefaultHookTestPayloadEvents = []string{
	"pre_tool_call", "post_tool_call", "pre_llm_call", "post_llm_call", "pre_verify",
	"on_session_start", "on_session_open", "on_session_end", "on_session_finalize",
	"on_session_reset", "on_session_delete", "pre_api_request", "post_api_request",
	"pre_auxiliary_call", "post_auxiliary_call", "post_curator_run", "subagent_stop",
}

// HasExplicitDefaultHookTestPayload reports a dedicated synthetic payload table entry.
func HasExplicitDefaultHookTestPayload(event string) bool {
	for _, e := range ExplicitDefaultHookTestPayloadEvents {
		if e == event {
			return true
		}
	}
	return false
}

// defaultHookTestPayloadTable is hermes_cli.hooks._DEFAULT_PAYLOADS (fixture; no spawn).
// Path-shaped curator values use TESTONLY- prefixes (official uses /home/user/.hermes/...);
// tests assert key presence, not path echo.
func defaultHookTestPayloadTable() map[string]map[string]any {
	return map[string]map[string]any{
		"pre_tool_call": {
			"tool_name": "terminal", "args": map[string]any{"command": "echo hello"},
			"session_id": "test-session", "task_id": "test-task", "tool_call_id": "test-call",
		},
		"post_tool_call": {
			"tool_name": "terminal", "args": map[string]any{"command": "echo hello"},
			"session_id": "test-session", "task_id": "test-task", "tool_call_id": "test-call",
			"result": `{"output": "hello"}`, "duration_ms": 42,
		},
		"pre_llm_call": {
			"session_id": "test-session", "user_message": "What is the weather?",
			"conversation_history": []any{}, "is_first_turn": true, "model": "gpt-4", "platform": "cli",
		},
		"post_llm_call": {"session_id": "test-session", "model": "gpt-4", "platform": "cli"},
		"pre_verify": {
			"session_id": "test-session", "platform": "cli", "model": "gpt-4", "coding": true,
			"attempt": 0, "final_response": "All done — the change is applied.",
			"changed_paths": []any{"src/app.tsx"},
		},
		"on_session_start":    {"session_id": "test-session"},
		"on_session_open":     {"session_id": "test-session", "platform": "cli", "reason": "create"},
		"on_session_end": {
			"session_id": "test-session", "task_id": "test-task", "turn_id": "test-turn",
			"completed": true, "failed": false, "interrupted": false,
			"turn_exit_reason": "text_response(stop)", "model": "gpt-4", "platform": "cli",
		},
		"on_session_finalize": {"session_id": "test-session"},
		"on_session_reset":    {"session_id": "test-session"},
		"on_session_delete":   {"session_id": "test-session", "reason": "delete", "profile": "default"},
		"pre_api_request": {
			"session_id": "test-session", "task_id": "test-task", "platform": "cli",
			"model": "claude-sonnet-4-6", "provider": "anthropic",
			"base_url": "https://api.anthropic.com", "api_mode": "anthropic_messages",
			"api_call_count": 1, "message_count": 4, "tool_count": 12,
			"approx_input_tokens": 2048, "request_char_count": 8192, "max_tokens": 4096,
		},
		"post_api_request": {
			"session_id": "test-session", "task_id": "test-task", "platform": "cli",
			"model": "claude-sonnet-4-6", "provider": "anthropic",
			"base_url": "https://api.anthropic.com", "api_mode": "anthropic_messages",
			"api_call_count": 1, "api_duration": 1.234,
			"started_at": 1756000000.0, "ended_at": 1756000001.234, "first_chunk_at": 1756000000.512,
			"finish_reason": "stop", "message_count": 4, "response_model": "claude-sonnet-4-6",
			"usage": map[string]any{"input_tokens": 2048, "output_tokens": 512}, "context_length": 200000,
			"assistant_content_chars": 1200, "assistant_tool_call_count": 0,
			"moa_references": nil,
		},
		"pre_auxiliary_call": {
			"aux_task": "title_generation", "session_id": "test-session", "task_id": "test-task",
			"turn_id": "test-turn", "api_request_id": "aux-0123abcd", "platform": "cli",
			"model": "claude-haiku-4-5", "provider": "anthropic",
			"base_url": "https://api.anthropic.com", "api_mode": "anthropic_messages",
			"api_call_count": 1, "retry_count": 0, "streaming": false, "message_count": 2,
			"tool_count": 0, "approx_input_tokens": 256, "request_char_count": 1024, "max_tokens": 64,
		},
		"post_auxiliary_call": {
			"aux_task": "title_generation", "session_id": "test-session", "task_id": "test-task",
			"turn_id": "test-turn", "api_request_id": "aux-0123abcd", "platform": "cli",
			"model": "claude-haiku-4-5", "provider": "anthropic",
			"base_url": "https://api.anthropic.com", "api_mode": "anthropic_messages",
			"api_call_count": 1, "retry_count": 0, "streaming": false, "api_duration": 0.42,
			"started_at": 1756000000.0, "ended_at": 1756000000.42, "finish_reason": "stop",
			"response_model": "claude-haiku-4-5", "usage": map[string]any{"input_tokens": 256, "output_tokens": 12},
			"assistant_content_chars": 40, "assistant_tool_call_count": 0, "error": nil, "error_type": nil,
		},
		"post_curator_run": {
			"run_dir":        "TESTONLY-home/logs/curator/20260101-000000",
			"run_json_path":  "TESTONLY-home/logs/curator/20260101-000000/run.json",
			"report_md_path": "TESTONLY-home/logs/curator/20260101-000000/REPORT.md",
			"dry_run":        false,
		},
		"subagent_stop": {
			"parent_session_id": "parent-sess", "child_role": nil,
			"child_summary": "Synthetic summary for hooks test", "child_status": "completed",
			"tool_call_history": []any{
				map[string]any{
					"tool_name": "write_file",
					"tool_input": map[string]any{
						"argument_keys": []any{"content", "path"},
						"targets":       map[string]any{"path": "notes/report.txt"},
					},
					"input_bytes": 128, "output_bytes": 32, "status": "ok",
				},
			},
			"duration_ms": 1234,
		},
	}
}

// DefaultHookTestPayloadKeys returns sorted keys for an event's synthetic payload (no values echoed).
func DefaultHookTestPayloadKeys(event string) []string {
	p := DefaultHookTestPayload(event)
	keys := make([]string, 0, len(p))
	for k := range p {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// MergeHookTestPayload applies --for-tool and optional extra JSON object onto the default payload.
func MergeHookTestPayload(event, forTool string, extra map[string]any) map[string]any {
	base := DefaultHookTestPayload(event)
	out := map[string]any{}
	for k, v := range base {
		out[k] = v
	}
	if forTool != "" {
		out["tool_name"] = forTool
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

// FixtureAllowlistPath builds a display path under a TESTONLY home (no real HERMES_HOME).
func FixtureAllowlistPath(homeDisplay string) string {
	homeDisplay = strings.TrimRight(homeDisplay, "/")
	if homeDisplay == "" {
		homeDisplay = "TESTONLY-home"
	}
	return homeDisplay + "/" + AllowlistFilename
}

// ShellHookNotAllowlistedRegisterWarning is register_from_config skip typography.
func ShellHookNotAllowlistedRegisterWarning(event, command, allowlistPath string) string {
	return fmt.Sprintf(
		"shell hook for %s (%s) not allowlisted in %s — skipped. Use --accept-hooks / "+
			"HERMES_ACCEPT_HOOKS=1 / hooks_auto_accept: true, or approve it at a CLI prompt "+
			"for this profile.", event, command, allowlistPath)
}

// ShellHookNotAllowlistedSyncWarning is sync_from_config skip typography (once-per-process).
func ShellHookNotAllowlistedSyncWarning(event, command, allowlistPath string) string {
	return fmt.Sprintf(
		"shell hook for %s (%s) not allowlisted in %s — skipped. Approve it at a CLI "+
			"prompt for this profile, or use --accept-hooks / HERMES_ACCEPT_HOOKS=1 / "+
			"hooks_auto_accept: true.", event, command, allowlistPath)
}

// ShellHooksRemovalSuspendedWarning is sync when allowlist unreadable or hooks malformed.
func ShellHooksRemovalSuspendedWarning(allowlistUnreadable bool) string {
	reason := "a hooks: entry in config.yaml is malformed"
	if allowlistUnreadable {
		reason = "the allowlist is unreadable"
	}
	return fmt.Sprintf("shell hooks: %s, so removed or revoked hooks stay registered until it is fixed", reason)
}

// ShellHookUnregisteredInfo is sync stale-removal info log.
func ShellHookUnregisteredInfo(event, command string) string {
	return fmt.Sprintf("shell hook unregistered (removed from config or allowlist): %s -> %s", event, command)
}

// ShellHookAutoApprovedInfo is --accept-hooks auto-approve info log.
func ShellHookAutoApprovedInfo(event, command string) string {
	return fmt.Sprintf("shell hook auto-approved via --accept-hooks / env / config: %s -> %s", event, command)
}

// HooksEventMustBeListWarning is parse_hooks non-list entries warning.
func HooksEventMustBeListWarning(eventName string, gotType string) string {
	return fmt.Sprintf("hooks.%s must be a list of hook definitions; got %s", eventName, gotType)
}

// ShellHookFailedWarning / ShellHookTimedOutWarning / ShellHookExitedWarning / ShellHookBlockingInfo
// are _evaluate_result log shapes (fixture; no spawn).
func ShellHookFailedWarning(event, command, errText string) string {
	return fmt.Sprintf("shell hook failed (event=%s command=%s): %s", event, command, errText)
}

func ShellHookTimedOutWarning(elapsed float64, event, command string) string {
	return fmt.Sprintf("shell hook timed out after %.2fs (event=%s command=%s)", elapsed, event, command)
}

func ShellHookBlockingInfo(exitCode int, event, command, message string) string {
	return fmt.Sprintf("shell hook exited %d — blocking (event=%s command=%s): %s", exitCode, event, command, message)
}

func ShellHookExitedWarning(exitCode int, event, command, stderr string) string {
	if len(stderr) > ShellHookStderrMessageLimit {
		stderr = stderr[:ShellHookStderrMessageLimit]
	}
	return fmt.Sprintf("shell hook exited %d (event=%s command=%s); stderr=%s", exitCode, event, command, stderr)
}

// ShellHookStdoutNotJSONWarning is _parse_response JSON failure (stdout clipped to 200).
func ShellHookStdoutNotJSONWarning(event, stdout string) string {
	if len(stdout) > 200 {
		stdout = stdout[:200]
	}
	return fmt.Sprintf("shell hook stdout was not valid JSON (event=%s): %s", event, stdout)
}

// OutboundPayloadSerializeFailedWarning is outbound serialize failure log (no send).
func OutboundPayloadSerializeFailedWarning(event, targetLabel string) string {
	return fmt.Sprintf("outbound webhook payload serialization failed (event=%s target=%s)", event, targetLabel)
}

// SkipLoggedKey is the (home, event, command) once-per-process skip key.
func SkipLoggedKey(homeKey, event, command string) [3]string {
	return [3]string{homeKey, event, command}
}

// RemovalSuspendedSkipKey is the sync suspended-removal sentinel key.
func RemovalSuspendedSkipKey(homeKey string) [3]string {
	return [3]string{homeKey, "", "removal"}
}
