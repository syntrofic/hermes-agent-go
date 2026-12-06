package plugins

import (
	"os"
	"path/filepath"
	"testing"
)

func TestShouldSkipHookCallbackSelection(t *testing.T) {
	supp := HookSuppressionKey{HookName: "pre_tool_call", CallbackID: "cb1"}
	gate := HookGateKey{HookSuppressionKey: supp, CallID: "call-a"}
	st := HookTimeoutState{
		Running:         map[HookGateKey]struct{}{},
		Abandoned:       map[HookSuppressionKey]map[HookGateKey]struct{}{},
		SuppressedUntil: map[HookSuppressionKey]float64{},
	}
	if ShouldSkipHookCallback(st, gate, 100) != HookSkipNone {
		t.Fatal("fresh")
	}
	st.Running[gate] = struct{}{}
	if ShouldSkipHookCallback(st, gate, 100) != HookSkipRunningOrSuppressed {
		t.Fatal("running")
	}
	delete(st.Running, gate)
	st.SuppressedUntil[supp] = 150
	if ShouldSkipHookCallback(st, gate, 100) != HookSkipRunningOrSuppressed {
		t.Fatal("suppressed")
	}
	if ShouldSkipHookCallback(st, gate, 200) != HookSkipNone {
		t.Fatal("suppression expired")
	}
	// fill abandoned to cap
	for i := 0; i < HookMaxAbandonedWorkers; i++ {
		g := HookGateKey{HookSuppressionKey: supp, CallID: "c" + string(rune('0'+i))}
		RecordHookAbandoned(&st, g)
	}
	if ShouldSkipHookCallback(st, gate, 200) != HookSkipAbandonedCap {
		t.Fatal("cap")
	}
	ReleaseHookGate(&st, HookGateKey{HookSuppressionKey: supp, CallID: "c0"})
	if len(st.Abandoned[supp]) != HookMaxAbandonedWorkers-1 {
		t.Fatalf("%d", len(st.Abandoned[supp]))
	}

	if HookSkippedAfterTimeoutWarning("pre_tool_call", "guard") !=
		"Hook 'pre_tool_call' callback guard skipped after previous timeout or while still running" {
		t.Fatal("skip warn")
	}
	wantCap := "Hook 'pre_tool_call' callback guard (unknown plugin) skipped: 3 abandoned worker(s) still running — the plugin is hung; fix or disable it (retried when a worker finishes)"
	if HookAbandonedCapWarning("pre_tool_call", "guard", "", 3) != wantCap {
		t.Fatal(HookAbandonedCapWarning("pre_tool_call", "guard", "", 3))
	}
	if HookTimedOutWarning("pre_tool_call", "guard", 5) !=
		"Hook 'pre_tool_call' callback guard timed out after 5s — skipping" {
		t.Fatal("timeout")
	}
	if HookWorkerStartFailedWarning("pre_tool_call", "guard", "boom") !=
		"Hook 'pre_tool_call' callback guard worker failed to start: boom — skipping" {
		t.Fatal("start")
	}
}

func TestValidateSkillNameAndInjectWarnings(t *testing.T) {
	me := "TESTONLY-plug"
	if err := ValidateSkillName("bad:name", me); err == "" || err[:10] != "Skill name" {
		t.Fatalf("%q", err)
	}
	if err := ValidateSkillName("bad name!", me); err != "Invalid skill name 'bad name!'. Must match [a-zA-Z0-9_-]+." {
		t.Fatalf("%q", err)
	}
	if err := ValidateSkillName("ok_skill", me); err != "" {
		t.Fatalf("%q", err)
	}
	q := SkillQualifiedName("foo.bar", true, "demo")
	if q != "foo-bar:demo" {
		t.Fatalf("%q", q)
	}
	dir := t.TempDir()
	missing := SkillMDPathUnder(dir)
	if RequireSkillMD(missing) != MissingSkillMDError(missing) {
		t.Fatal("missing")
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("# TESTONLY\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if RequireSkillMD(missing) != "" {
		t.Fatal("present")
	}
	if !SkillClashRefused(true, map[string]any{"plugin_key": "other"}, me) {
		t.Fatal("portable clash")
	}
	if SkillClashRefused(false, map[string]any{"portable": false, "plugin_key": "other"}, me) {
		t.Fatal("native ok")
	}
	owners := PluginSkillOwners("x:y", nil)
	if _, ok := owners["x"]; !ok {
		t.Fatal(owners)
	}
	if InjectMessageBothTargetsWarning() != "inject_message: pass session_key or origin, not both" {
		t.Fatal("both")
	}
	if InjectMessageGatewayDeniedWarning(me) !=
		"inject_message: gateway injection denied for plugin TESTONLY-plug; set plugins.entries.TESTONLY-plug.allow_gateway_injection: true to allow it" {
		t.Fatal("denied")
	}
	_ = InjectMessageKeylessNeedsSessionWarning()
	_ = InjectMessageOriginShapeWarning()
	_ = InjectMessageNoGatewayWarning()
	_ = SkillAlreadyRegisteredError("TESTONLY-plug:demo", "other")
}
