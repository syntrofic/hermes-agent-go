package plugins

import (
	"strings"
	"testing"
)

func TestDefaultHookTestPayloadKeyCoverage(t *testing.T) {
	if len(ExplicitDefaultHookTestPayloadEvents) != 17 {
		t.Fatalf("events=%d", len(ExplicitDefaultHookTestPayloadEvents))
	}
	required := map[string][]string{
		"pre_tool_call":       {"tool_name", "args", "session_id", "task_id", "tool_call_id"},
		"post_tool_call":      {"tool_name", "args", "session_id", "result", "duration_ms"},
		"pre_llm_call":        {"session_id", "user_message", "conversation_history", "is_first_turn", "model", "platform"},
		"post_llm_call":       {"session_id", "model", "platform"},
		"pre_verify":          {"session_id", "platform", "model", "coding", "attempt", "final_response", "changed_paths"},
		"on_session_start":    {"session_id"},
		"on_session_open":     {"session_id", "platform", "reason"},
		"on_session_end":      {"session_id", "completed", "failed", "interrupted", "turn_exit_reason"},
		"on_session_finalize": {"session_id"},
		"on_session_reset":    {"session_id"},
		"on_session_delete":   {"session_id", "reason", "profile"},
		"pre_api_request":     {"session_id", "provider", "api_mode", "approx_input_tokens", "max_tokens"},
		"post_api_request":    {"session_id", "usage", "moa_references", "finish_reason"},
		"pre_auxiliary_call":  {"aux_task", "api_request_id", "streaming", "max_tokens"},
		"post_auxiliary_call": {"aux_task", "error", "error_type", "usage"},
		"post_curator_run":    {"run_dir", "run_json_path", "report_md_path", "dry_run"},
		"subagent_stop":       {"parent_session_id", "child_summary", "tool_call_history", "duration_ms"},
	}
	for _, event := range ExplicitDefaultHookTestPayloadEvents {
		if !HasExplicitDefaultHookTestPayload(event) {
			t.Fatalf("missing flag %s", event)
		}
		p := DefaultHookTestPayload(event)
		keys := map[string]struct{}{}
		for _, k := range DefaultHookTestPayloadKeys(event) {
			keys[k] = struct{}{}
		}
		for _, want := range required[event] {
			if _, ok := keys[want]; !ok {
				t.Fatalf("%s missing key %s (have %v)", event, want, DefaultHookTestPayloadKeys(event))
			}
		}
		// Never require or echo api_key; curator paths must be TESTONLY-
		if _, ok := p["api_key"]; ok {
			t.Fatalf("%s must not carry api_key", event)
		}
		if event == "post_curator_run" {
			for _, k := range []string{"run_dir", "run_json_path", "report_md_path"} {
				s, _ := p[k].(string)
				if !strings.HasPrefix(s, "TESTONLY-") {
					t.Fatalf("%s %s not TESTONLY", event, k)
				}
			}
		}
	}
	// fallback
	fb := DefaultHookTestPayload("on_stream_delta")
	if fb["session_id"] != "test-session" || len(fb) != 1 {
		t.Fatalf("%v", fb)
	}
	merged := MergeHookTestPayload("pre_tool_call", "write_file", map[string]any{"extra_flag": true})
	if merged["tool_name"] != "write_file" || merged["extra_flag"] != true {
		t.Fatalf("%v", merged)
	}
}

func TestShellHookSkipAndEvaluateLogShapes(t *testing.T) {
	ap := FixtureAllowlistPath("TESTONLY-home")
	if ap != "TESTONLY-home/"+AllowlistFilename {
		t.Fatalf("%q", ap)
	}
	w := ShellHookNotAllowlistedRegisterWarning("pre_tool_call", "TESTONLY-hook.sh", ap)
	if !strings.Contains(w, "not allowlisted") || !strings.Contains(w, "TESTONLY-home/") {
		t.Fatalf("%q", w)
	}
	w = ShellHookNotAllowlistedSyncWarning("pre_tool_call", "TESTONLY-hook.sh", ap)
	if !strings.Contains(w, "Approve it at a CLI") {
		t.Fatalf("%q", w)
	}
	if !strings.Contains(ShellHooksRemovalSuspendedWarning(true), "allowlist is unreadable") {
		t.Fatal("unreadable")
	}
	if !strings.Contains(ShellHooksRemovalSuspendedWarning(false), "malformed") {
		t.Fatal("malformed")
	}
	if ShellHookUnregisteredInfo("pre_tool_call", "TESTONLY-hook.sh") !=
		"shell hook unregistered (removed from config or allowlist): pre_tool_call -> TESTONLY-hook.sh" {
		t.Fatal("unreg")
	}
	if !strings.Contains(ShellHookAutoApprovedInfo("pre_tool_call", "TESTONLY-hook.sh"), "auto-approved") {
		t.Fatal("auto")
	}
	if HooksEventMustBeListWarning("pre_tool_call", "dict") !=
		"hooks.pre_tool_call must be a list of hook definitions; got dict" {
		t.Fatal("list")
	}
	if !strings.Contains(ShellHookFailedWarning("pre_tool_call", "TESTONLY-hook.sh", "command not found"), "failed") {
		t.Fatal("fail")
	}
	if ShellHookTimedOutWarning(1.5, "pre_tool_call", "TESTONLY-hook.sh") !=
		"shell hook timed out after 1.50s (event=pre_tool_call command=TESTONLY-hook.sh)" {
		t.Fatal("timeout")
	}
	if !strings.Contains(ShellHookBlockingInfo(2, "pre_tool_call", "TESTONLY-hook.sh", "nope"), "blocking") {
		t.Fatal("block")
	}
	long := strings.Repeat("x", 500)
	ew := ShellHookExitedWarning(1, "pre_tool_call", "TESTONLY-hook.sh", long)
	if !strings.Contains(ew, "exited 1") {
		t.Fatalf("%q", ew)
	}
	idx := strings.Index(ew, "stderr=")
	if idx < 0 || len(ew[idx+len("stderr="):]) != ShellHookStderrMessageLimit {
		t.Fatalf("stderr clip: %d", len(ew[idx+len("stderr="):]))
	}
	sw := ShellHookStdoutNotJSONWarning("pre_tool_call", strings.Repeat("y", 250))
	if !strings.Contains(sw, "not valid JSON") {
		t.Fatalf("%q", sw)
	}
	idx = strings.Index(sw, "): ")
	if idx < 0 || len(sw[idx+len("): "):]) != 200 {
		t.Fatalf("stdout clip: %d", len(sw[idx+len("): "):]))
	}
	if !strings.Contains(OutboundPayloadSerializeFailedWarning("pre_tool_call", "TESTONLY-name"), "serialization failed") {
		t.Fatal("outbound")
	}
	if SkipLoggedKey("/TESTONLY/home", "pre_tool_call", "TESTONLY-hook.sh")[2] != "TESTONLY-hook.sh" {
		t.Fatal("skip key")
	}
	if RemovalSuspendedSkipKey("/TESTONLY/home") != [3]string{"/TESTONLY/home", "", "removal"} {
		t.Fatal("removal key")
	}
}
