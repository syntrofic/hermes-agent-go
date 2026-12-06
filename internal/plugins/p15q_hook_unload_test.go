package plugins

import (
	"testing"
)

func TestComposeHookInvokeAndIter(t *testing.T) {
	if !SafeWorkerInvokeHookReturnsEmpty(true) || SafeWorkerInvokeHookReturnsEmpty(false) {
		t.Fatal("safe worker")
	}
	bag := CallbackBag{"pre_tool_call": {"TESTONLY-a", "TESTONLY-b"}}
	ids := IterHookCallbackIDs(bag, "pre_tool_call", false)
	if len(ids) != 2 || ids[0] != "TESTONLY-a" {
		t.Fatalf("%v", ids)
	}
	if IterHookCallbackIDs(bag, "pre_tool_call", true) != nil {
		t.Fatal("safe iter")
	}
	if IterHookCallbackIDs(bag, "missing", false) != nil {
		t.Fatal("missing")
	}

	observer := ComposeHookCallbackOutcomes("post_tool_call", []HookCallbackOutcome{
		{Kind: HookOutcomeNil, CallbackID: "TESTONLY-n"},
		{Kind: HookOutcomeSkipped, CallbackID: "TESTONLY-s"},
		{Kind: HookOutcomeRaised, CallbackID: "TESTONLY-r", ExcType: "TypeError", ExcText: "boom"},
		{Kind: HookOutcomeValue, CallbackID: "TESTONLY-v", Value: map[string]any{"ok": true}},
		{Kind: HookOutcomeValue, CallbackID: "TESTONLY-nilval", Value: nil},
	})
	if len(observer.Results) != 1 || len(observer.FailedIDs) != 2 {
		t.Fatalf("%+v", observer)
	}
	if observer.FailedIDs[0] != "TESTONLY-s" || observer.FailedIDs[1] != "TESTONLY-r" {
		t.Fatalf("%v", observer.FailedIDs)
	}

	closed := ComposeHookCallbackOutcomes("pre_tool_call", []HookCallbackOutcome{
		{Kind: HookOutcomeSkipped, CallbackID: "TESTONLY-guard"},
		{Kind: HookOutcomeRaised, CallbackID: "TESTONLY-guard2", ExcType: "TypeError", ExcText: "x"},
		{Kind: HookOutcomeValue, CallbackID: "TESTONLY-ok", Value: "keep"},
	})
	if len(closed.Results) != 3 || len(closed.FailedIDs) != 2 {
		t.Fatalf("%+v", closed)
	}
	block0, ok := closed.Results[0].(map[string]string)
	if !ok || block0["action"] != "block" || block0["message"] != PreToolCallTimeoutBlockMessage {
		t.Fatalf("%T %+v", closed.Results[0], closed.Results[0])
	}
	block1, ok := closed.Results[1].(map[string]string)
	if !ok || block1["action"] != "block" {
		t.Fatalf("%+v", closed.Results[1])
	}
	if closed.Results[2] != "keep" {
		t.Fatal("value")
	}

	kw, res := PlanInvokeHook("gateway_platform_event", false, map[string]any{"a": 1}, nil)
	if _, has := kw["telemetry_schema_version"]; has || kw["a"] != 1 || len(res.Results) != 0 {
		t.Fatalf("%v %+v", kw, res)
	}
	kw, res = PlanInvokeHook("pre_tool_call", false, map[string]any{"a": 1}, []HookCallbackOutcome{
		{Kind: HookOutcomeValue, Value: 7},
	})
	if kw["telemetry_schema_version"] != ObserverSchemaVersion || len(res.Results) != 1 || res.Results[0] != 7 {
		t.Fatalf("%v %+v", kw, res)
	}
	kw, res = PlanInvokeHook("pre_tool_call", true, map[string]any{"a": 1}, []HookCallbackOutcome{
		{Kind: HookOutcomeValue, Value: 7},
	})
	if _, has := kw["telemetry_schema_version"]; has || len(res.Results) != 0 {
		t.Fatalf("safe plan %v %+v", kw, res)
	}
}

func TestRemoveCallbackRestoreAndPlanUnload(t *testing.T) {
	bag := CallbackBag{
		"pre_tool_call": {"TESTONLY-a", "TESTONLY-b", "TESTONLY-a"},
		"post_tool_call": {"TESTONLY-c"},
	}
	bag = RemoveCallbackFromBag(bag, "pre_tool_call", "TESTONLY-a")
	if len(bag["pre_tool_call"]) != 2 || bag["pre_tool_call"][0] != "TESTONLY-a" || bag["pre_tool_call"][1] != "TESTONLY-b" {
		t.Fatalf("%v", bag["pre_tool_call"])
	}
	bag = RemoveCallbackFromBag(bag, "pre_tool_call", "TESTONLY-a")
	if len(bag["pre_tool_call"]) != 1 || bag["pre_tool_call"][0] != "TESTONLY-b" {
		t.Fatalf("%v", bag["pre_tool_call"])
	}
	bag = RemoveCallbackFromBag(bag, "pre_tool_call", "TESTONLY-b")
	if _, ok := bag["pre_tool_call"]; ok {
		t.Fatal("popped")
	}
	if len(bag["post_tool_call"]) != 1 {
		t.Fatal("other key")
	}
	bag = RemoveCallbackFromBag(bag, "post_tool_call", "missing")
	if len(bag["post_tool_call"]) != 1 {
		t.Fatal("noop")
	}

	got, ok := RestoreValue("live", "live", "prev")
	if !ok || got != "prev" {
		t.Fatalf("%v %v", got, ok)
	}
	got, ok = RestoreValue("other", "live", "prev")
	if ok || got != "" {
		t.Fatalf("%v %v", got, ok)
	}

	a := NewPluginRegistration("tool", "t1", "plug-a", nil)
	b := NewPluginRegistration("hook", "pre_tool_call", "plug-b", nil)
	pers := NewPluginRegistration("tool", "auth", "plug-a", nil, WithPersistent(true))
	order := []*PluginRegistration{a, b}
	ownership := map[string][]*PluginRegistration{
		"plug-a": {a, pers},
		"plug-b": {b},
	}
	ownKeys := map[string]struct{}{"plug-a": {}, "plug-b": {}}
	plugins := map[string]string{"plug-a": "A", "plug-b": "B"}

	all := PlanUnloadScoped(nil, ownKeys, plugins, order, ownership)
	if !all.UnloadAll || !all.Found || len(all.TargetKeys) != 2 || len(all.Registrations) != 2 {
		t.Fatalf("%+v", all)
	}

	req := "plug-a"
	one := PlanUnloadScoped(&req, ownKeys, plugins, order, ownership)
	if one.UnloadAll || !one.Found || len(one.TargetKeys) != 1 {
		t.Fatalf("%+v", one)
	}
	// order entry a + persistent pers
	if len(one.Registrations) != 2 {
		t.Fatalf("regs %d", len(one.Registrations))
	}
	missing := "nope"
	none := PlanUnloadScoped(&missing, ownKeys, plugins, order, ownership)
	if none.Found || len(none.TargetKeys) != 0 || len(none.Registrations) != 0 {
		t.Fatalf("%+v", none)
	}
}
