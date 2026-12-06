package plugins

import (
	"strings"
	"testing"
)

func TestResolveHookCallbackTimeoutClamp(t *testing.T) {
	r := ResolveHookCallbackTimeout(nil)
	if r.Timeout != HookCallbackTimeoutSecs || r.Warning != "" {
		t.Fatalf("%+v", r)
	}
	r = ResolveHookCallbackTimeout(map[string]any{})
	if r.Timeout != HookCallbackTimeoutSecs {
		t.Fatalf("%+v", r)
	}
	r = ResolveHookCallbackTimeout(map[string]any{"hook_callback_timeout": 12})
	if r.Timeout != 12 || r.Warning != "" {
		t.Fatalf("%+v", r)
	}
	r = ResolveHookCallbackTimeout(map[string]any{"hook_callback_timeout": 0})
	if r.Timeout != 0 || ThreadedHookPathEnabled(r.Timeout) {
		t.Fatalf("zero disables threaded: %+v", r)
	}
	r = ResolveHookCallbackTimeout(map[string]any{"hook_callback_timeout": -1})
	if r.Timeout != HookCallbackTimeoutSecs || !strings.Contains(r.Warning, "negative") {
		t.Fatalf("%+v", r)
	}
	r = ResolveHookCallbackTimeout(map[string]any{"hook_callback_timeout": 9999})
	if r.Timeout != MaxHookCallbackTimeoutSecs || !strings.Contains(r.Warning, "clamping") {
		t.Fatalf("%+v", r)
	}
	r = ResolveHookCallbackTimeout(map[string]any{"hook_callback_timeout": "nope"})
	if r.Timeout != HookCallbackTimeoutSecs || !strings.Contains(r.Warning, "not a number") {
		t.Fatalf("%+v", r)
	}
	// HookUsesCallbackTimeout still false when timeout disabled
	if HookUsesCallbackTimeout("pre_tool_call", 0) {
		t.Fatal("disabled")
	}
}

func TestMiddlewareValidAndTrackAdmit(t *testing.T) {
	if len(ValidMiddleware) != 4 || !IsValidMiddlewareName(ToolRequestMiddleware) {
		t.Fatal("middleware set")
	}
	warn := UnknownMiddlewareWarning("TESTONLY-plug", "not_a_mw")
	if !strings.Contains(warn, "unknown middleware") || !strings.Contains(warn, "tool_request") {
		t.Fatalf("%q", warn)
	}
	adm := AdmitTrackedCallback("TESTONLY-plug", "middleware", ToolRequestMiddleware, ValidMiddleware)
	if !adm.Known || adm.Warning != "" || !strings.Contains(adm.Debug, "registered middleware") {
		t.Fatalf("%+v", adm)
	}
	adm = AdmitTrackedCallback("TESTONLY-plug", "middleware", "bogus", ValidMiddleware)
	if adm.Known || adm.Warning == "" {
		t.Fatalf("%+v", adm)
	}
	adm = AdmitTrackedCallback("TESTONLY-plug", "hook", "pre_tool_call", ValidHooks)
	if !adm.Known {
		t.Fatal("valid hook")
	}
	adm = AdmitTrackedCallback("TESTONLY-plug", "hook", "nope", ValidHooks)
	if adm.Known || adm.Warning != UnknownHookWarning("TESTONLY-plug", "nope") {
		t.Fatalf("%+v", adm)
	}

	st := HookTimeoutState{}
	supp := HookSuppressionKey{HookName: "pre_tool_call", CallbackID: "TESTONLY-cb"}
	until := SuppressionDeadlineAfterTimeout(100)
	if until != 160 {
		t.Fatalf("%g", until)
	}
	SetHookSuppressedUntil(&st, supp, until)
	gate := HookGateKey{HookSuppressionKey: supp, CallID: "c1"}
	if ShouldSkipHookCallback(st, gate, 150) != HookSkipRunningOrSuppressed {
		t.Fatal("suppressed")
	}
	if ShouldSkipHookCallback(st, gate, 161) != HookSkipNone {
		t.Fatal("expired")
	}

	obs := EnsureTelemetrySchemaVersion("pre_tool_call", map[string]any{"x": 1})
	if obs["telemetry_schema_version"] != ObserverSchemaVersion || obs["x"] != 1 {
		t.Fatalf("%v", obs)
	}
	mw := MiddlewarePayloadDefaults(map[string]any{})
	if mw["middleware_schema_version"] != MiddlewareSchemaVersion ||
		mw["telemetry_schema_version"] != ObserverSchemaVersion {
		t.Fatalf("%v", mw)
	}
	mw2 := MiddlewarePayloadDefaults(map[string]any{"middleware_schema_version": "keep"})
	if mw2["middleware_schema_version"] != "keep" {
		t.Fatal("preserve")
	}
}
