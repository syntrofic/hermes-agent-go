package plugins

import (
	"strings"
	"testing"
)

func TestParseShellHooksConfigAndEntry(t *testing.T) {
	specs, complete, warns := ParseShellHooks(nil)
	if !complete || len(specs) != 0 || len(warns) != 0 {
		t.Fatalf("nil: %+v complete=%v warns=%v", specs, complete, warns)
	}
	specs, complete, warns = ParseShellHooks(map[string]any{
		"transform_api_error_classification": []any{
			map[string]any{"command": "TESTONLY-bad.sh"},
		},
		"pre_tool_call": []any{
			map[string]any{"command": " TESTONLY-hook.sh ", "timeout": 10, "matcher": "write_.*", "fail_closed": true},
			"not-a-map",
			map[string]any{"command": ""},
		},
		"pre_llm_call": []any{
			map[string]any{"command": "TESTONLY-llm.sh", "matcher": "x", "fail_closed": true, "timeout": 999},
		},
		"not_a_real_hook_zzzz": []any{map[string]any{"command": "TESTONLY-x.sh"}},
		"output_spill":        map[string]any{"x": 1},
	})
	if complete {
		t.Fatal("expected incomplete due to bad entries / unknown")
	}
	foundUnsupported := false
	foundUnknown := false
	for _, w := range warns {
		if strings.Contains(w, "Python-plugin-only") && strings.Contains(w, "transform_api_error_classification") {
			foundUnsupported = true
		}
		if strings.Contains(w, "unknown hook event") {
			foundUnknown = true
		}
	}
	if !foundUnsupported || !foundUnknown {
		t.Fatalf("warns=%v", warns)
	}
	var pre *ShellHookSpec
	var llm *ShellHookSpec
	for i := range specs {
		switch specs[i].Event {
		case "pre_tool_call":
			pre = &specs[i]
		case "pre_llm_call":
			llm = &specs[i]
		}
	}
	if pre == nil || pre.Command != "TESTONLY-hook.sh" || pre.Timeout != 10 || !pre.FailClosed || !pre.HasMatcher || pre.Matcher != "write_.*" {
		t.Fatalf("pre=%+v", pre)
	}
	if llm == nil || llm.HasMatcher || llm.FailClosed || llm.Timeout != MaxShellHookTimeoutSeconds {
		t.Fatalf("llm=%+v warns=%v", llm, warns)
	}
}

func TestEvaluateShellHookResultAndResolveBlock(t *testing.T) {
	spec := ShellHookSpec{Event: "pre_tool_call", Command: "TESTONLY-hook.sh", Timeout: 5, FailClosed: true}
	got := EvaluateShellHookResult(spec, ShellHookSpawnDiag{Error: "command not found"})
	if got["action"] != "block" || !strings.Contains(got["message"].(string), "failed closed") {
		t.Fatalf("%v", got)
	}
	got = EvaluateShellHookResult(spec, ShellHookSpawnDiag{
		ReturnCode: ShellHookBlockExitCode, Stderr: "nope",
	})
	if got["message"] != "nope" {
		t.Fatalf("%v", got)
	}
	got = EvaluateShellHookResult(spec, ShellHookSpawnDiag{
		ReturnCode: 0, Stdout: `{"action":"approve","message":"pls"}`,
	})
	if got["action"] != "approve" || got["message"] != "pls" {
		t.Fatalf("%v", got)
	}
	openSpec := ShellHookSpec{Event: "pre_llm_call", Command: "TESTONLY-x.sh"}
	if EvaluateShellHookResult(openSpec, ShellHookSpawnDiag{Error: "x"}) != nil {
		t.Fatal("fail open")
	}
	parsed := ParseShellHookResponse("pre_verify", `{"decision":"block","reason":" keep "}`)
	if parsed["action"] != "continue" || parsed["message"] != "keep" {
		t.Fatalf("%v", parsed)
	}

	block := ResolveBlockFromDirective(PreToolCallDirective{Action: "block", Message: "stop"}, "demo", nil)
	if block == nil || *block != "stop" {
		t.Fatalf("%v", block)
	}
	if ResolveBlockFromDirective(PreToolCallDirective{}, "demo", nil) != nil {
		t.Fatal("proceed")
	}
	denied := ResolveBlockFromDirective(PreToolCallDirective{Action: "approve"}, "demo", &ApprovalGateResult{Approved: false})
	if denied == nil || *denied != "BLOCKED: plugin approval required for demo" {
		t.Fatalf("%v", denied)
	}
	failed := ResolveBlockFromDirective(PreToolCallDirective{Action: "approve"}, "demo", &ApprovalGateResult{Errored: true})
	if failed == nil || *failed != "BLOCKED: plugin approval gate failed for demo" {
		t.Fatalf("%v", failed)
	}
	if ResolveBlockFromDirective(PreToolCallDirective{Action: "approve"}, "demo", &ApprovalGateResult{Approved: true}) != nil {
		t.Fatal("approved proceeds")
	}
	a, msg, ok := BackCompatDirectiveTuple(PreToolCallDirective{Action: "block", Message: "m"})
	if !ok || a != "block" || msg != "m" {
		t.Fatal("tuple")
	}
	if BlockMessageOnly(PreToolCallDirective{Action: "approve", Message: "x"}) != nil {
		t.Fatal("approve invisible")
	}
}
