package plugins

import (
	"strings"
	"testing"
)

func TestHookCallIdentityAndTimeoutUse(t *testing.T) {
	id, ok := HookCallIdentity(map[string]any{"tool_call_id": "tc-1", "turn_id": "tu"}, "pre_tool_call")
	if !ok || id != "tc-1" {
		t.Fatalf("%q %v", id, ok)
	}
	id, ok = HookCallIdentity(map[string]any{"turn_id": "tu-2"}, "post_tool_call")
	if !ok || id != "tu-2" {
		t.Fatalf("%q", id)
	}
	id, ok = HookCallIdentity(map[string]any{"session_key": "sk"}, "pre_command")
	if !ok || id != "sk" {
		t.Fatalf("%q", id)
	}
	_, ok = HookCallIdentity(map[string]any{"tool_call_id": ""}, "pre_tool_call")
	if ok {
		t.Fatal("empty")
	}
	if HookUsesCallbackTimeout("pre_tool_call", 5) != true {
		t.Fatal("fail-closed")
	}
	if HookUsesCallbackTimeout("subagent_stop", 5) {
		t.Fatal("caller thread")
	}
	if HookUsesCallbackTimeout("post_tool_call", 0) {
		t.Fatal("timeout 0")
	}
	if HookUsesCallbackTimeout("unknown_hook", 5) {
		t.Fatal("unlisted")
	}
	if PreToolCallTimeoutBlockMessage != "pre_tool_call plugin callback timed out or is still running" {
		t.Fatal("block msg")
	}
}

func TestHookFailureDedupeAndBlueprintWarnings(t *testing.T) {
	reported := map[HookFailureKey]struct{}{}
	key := MakeHookFailureKey("pre_tool_call", "mod", "guard", "TypeError", "x")
	if !ShouldReportHookFailure(reported, key) {
		t.Fatal("first")
	}
	if ShouldReportHookFailure(reported, key) {
		t.Fatal("repeat")
	}
	long := strings.Repeat("a", 250)
	k2 := MakeHookFailureKey("h", "m", "q", "E", long)
	if len(k2.ExcText) != 200 {
		t.Fatalf("%d", len(k2.ExcText))
	}
	warn := HookFailureWarning("Hook", "pre_tool_call", "guard", "TypeError('x')", []string{"tool_name", "args"})
	want := "Hook 'pre_tool_call' callback guard raised: TypeError('x') (hook provides: args, tool_name; identical failures are logged at DEBUG from now on)"
	if warn != want {
		t.Fatalf("%q", warn)
	}
	again := HookFailureAgainDebug("Hook", "pre_tool_call", "guard", "TypeError('x')")
	if again != "Hook 'pre_tool_call' callback guard raised again: TypeError('x')" {
		t.Fatalf("%q", again)
	}
	msg := PolicyErrorBlockMessage("pre_tool_call", "guard", "TypeError", "boom")
	if msg != "pre_tool_call plugin callback guard raised TypeError: boom" {
		t.Fatalf("%q", msg)
	}
	rej := AutomationBlueprintRejectedWarning("TESTONLY-plug", "demo", "bad schedule")
	if rej != "Plugin 'TESTONLY-plug' automation blueprint 'demo' rejected: bad schedule" {
		t.Fatalf("%q", rej)
	}
	dup := AutomationBlueprintAlreadyRegisteredWarning("TESTONLY-plug", "demo")
	if dup != "Plugin 'TESTONLY-plug' automation blueprint 'demo' is already registered" {
		t.Fatalf("%q", dup)
	}
}
