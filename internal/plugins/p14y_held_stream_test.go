package plugins

import (
	"reflect"
	"testing"
)

func TestFailClosedBlockDirectives(t *testing.T) {
	if !IsFailClosedHook("pre_tool_call") || IsFailClosedHook("post_tool_call") {
		t.Fatal("fail-closed set")
	}
	d, ok := FailClosedBlockOnSkip("pre_tool_call")
	if !ok || d.Action != "block" || d.Message != PreToolCallTimeoutBlockMessage {
		t.Fatalf("%+v ok=%v", d, ok)
	}
	if _, ok := FailClosedBlockOnSkip("post_tool_call"); ok {
		t.Fatal("observer skip")
	}
	d, ok = FailClosedBlockOnRaise("pre_tool_call", "guard", "TypeError", "boom")
	if !ok || d.AsMap()["message"] != "pre_tool_call plugin callback guard raised TypeError: boom" {
		t.Fatalf("%+v", d)
	}
	if _, ok := FailClosedBlockOnRaise("post_tool_call", "g", "E", "x"); ok {
		t.Fatal("observer raise")
	}
	m := PreToolCallTimeoutBlockDirective().AsMap()
	if m["action"] != "block" || m["message"] != PreToolCallTimeoutBlockMessage {
		t.Fatalf("%v", m)
	}
}

func TestHeldStreamSelectionAndRewrite(t *testing.T) {
	if ShouldApplyHoldStream(StreamHoldingHook, true) != true {
		t.Fatal("apply")
	}
	if ShouldApplyHoldStream("pre_tool_call", true) {
		t.Fatal("ignore other hooks")
	}
	warn := HoldStreamIgnoredWarning("TESTONLY-plug", "pre_tool_call")
	want := "Plugin 'TESTONLY-plug' set hold_stream on 'pre_tool_call'; only transform_llm_output rewrites the reply, ignored"
	if warn != want {
		t.Fatalf("%q", warn)
	}

	hold := NewPluginRegistration("hook", StreamHoldingHook, "p", nil, WithHoldStream(true))
	ownership := map[string][]*PluginRegistration{"p": {hold}}
	hooks := map[string][]string{StreamHoldingHook: {"cb-a", "cb-b"}}
	ids := SelectHeldTransformIDs(ownership, hooks)
	if !reflect.DeepEqual(ids, []string{"cb-a", "cb-b"}) {
		t.Fatalf("%v", ids)
	}
	hold.Dispose()
	if SelectHeldTransformIDs(ownership, hooks) != nil {
		t.Fatal("no hold after dispose")
	}

	rw, failed := FirstHeldTransformRewrite([]any{nil, "", "rewritten", "later"}, false)
	if rw != "rewritten" || failed {
		t.Fatalf("%q %v", rw, failed)
	}
	rw, failed = FirstHeldTransformRewrite([]any{nil, 1}, true)
	if rw != "" || !failed {
		t.Fatalf("%q %v", rw, failed)
	}
	if AsyncHookTimedOutWarning("pre_tool_call", "guard", 5) !=
		"Hook 'pre_tool_call' callback guard timed out after 5s" {
		t.Fatal(AsyncHookTimedOutWarning("pre_tool_call", "guard", 5))
	}
}
