package plugins

import (
	"reflect"
	"testing"
)

func TestHookCallbackKwargsNarrowing(t *testing.T) {
	payload := map[string]any{"tool_name": "x", "args": "{}", "extra": 1}
	full := HookCallbackKwargs(nil, false, payload)
	if !reflect.DeepEqual(full, payload) || full["extra"] != 1 {
		t.Fatalf("%v", full)
	}
	// **kwargs
	got := HookCallbackKwargs([]HookParamSpec{{Name: "kwargs", Kind: HookParamVarKeyword}}, true, payload)
	if !reflect.DeepEqual(got, payload) {
		t.Fatalf("%v", got)
	}
	// narrow
	got = HookCallbackKwargs([]HookParamSpec{
		{Name: "tool_name", Kind: HookParamPositionalOrKeyword},
		{Name: "args", Kind: HookParamKeywordOnly},
		{Name: "ignored_pos", Kind: HookParamOther},
	}, true, payload)
	if len(got) != 2 || got["tool_name"] != "x" || got["args"] != "{}" {
		t.Fatalf("%v", got)
	}
	if _, ok := got["extra"]; ok {
		t.Fatal("extra leaked")
	}
}

func TestTelemetryAndSubscriptions(t *testing.T) {
	kw := EnsureTelemetrySchemaVersion("pre_tool_call", map[string]any{"a": 1})
	if kw["telemetry_schema_version"] != ObserverSchemaVersion || kw["a"] != 1 {
		t.Fatalf("%v", kw)
	}
	kw = EnsureTelemetrySchemaVersion("gateway_platform_event", map[string]any{"a": 1})
	if _, ok := kw["telemetry_schema_version"]; ok {
		t.Fatal("gateway must not force schema")
	}
	kw = EnsureTelemetrySchemaVersion("pre_tool_call", map[string]any{"telemetry_schema_version": "keep"})
	if kw["telemetry_schema_version"] != "keep" {
		t.Fatal("setdefault")
	}
	if PluginCommandAwaitTimeoutError() != "Plugin command async handler did not complete within 30s" {
		t.Fatal(PluginCommandAwaitTimeoutError())
	}
	if EventSubscriberMustBeCallable() != "Event subscriber callback must be callable" {
		t.Fatal("callable")
	}
	if QualifyPluginEvent("TESTONLY-plug", "ping") != "TESTONLY-plug:ping" {
		t.Fatal("qualify")
	}

	subs := AppendEventSubscription(nil, "TESTONLY-plug:ping", "owner-a", "cb1")
	subs = AppendEventSubscription(subs, "TESTONLY-plug:ping", "owner-b", "cb2")
	subs = AppendEventSubscription(subs, "other:evt", "owner-a", "cb3")
	subs, n := RemovePluginSubscriptions(subs, "owner-a")
	if n != 2 || len(subs) != 1 || len(subs["TESTONLY-plug:ping"]) != 1 ||
		subs["TESTONLY-plug:ping"][0].Owner != "owner-b" {
		t.Fatalf("n=%d subs=%v", n, subs)
	}
}
