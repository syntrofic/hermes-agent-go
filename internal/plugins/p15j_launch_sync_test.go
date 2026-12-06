package plugins

import (
	"strings"
	"testing"
)

func TestLaunchConsentAndSyncSelection(t *testing.T) {
	home := "/TESTONLY/home"
	a := ShellHookSpec{Event: "pre_tool_call", Command: "TESTONLY-a.sh", HasMatcher: true, Matcher: "write_.*"}
	b := ShellHookSpec{Event: "pre_tool_call", Command: "TESTONLY-b.sh"}
	c := ShellHookSpec{Event: "post_tool_call", Command: "TESTONLY-c.sh"}

	saved := ApprovedPairs([]any{
		map[string]any{"event": "pre_tool_call", "command": "TESTONLY-a.sh"},
	})
	adds := ComputeLaunchConsentAdds(home, []ShellHookSpec{a, b}, saved)
	if len(adds) != 1 {
		t.Fatalf("%v", adds)
	}
	if _, ok := adds[MakeLaunchConsentKey(home, b)]; !ok {
		t.Fatal("expected b in launch consent")
	}

	launch := map[LaunchConsentKey]struct{}{
		MakeLaunchConsentKey(home, b): {},
		MakeLaunchConsentKey("/other", c): {},
	}
	// b later saved → prune
	saved2 := ApprovedPairs([]any{
		map[string]any{"event": "pre_tool_call", "command": "TESTONLY-a.sh"},
		map[string]any{"event": "pre_tool_call", "command": "TESTONLY-b.sh"},
	})
	pruned := PruneLaunchConsentNowSaved(home, launch, saved2)
	if _, ok := pruned[MakeLaunchConsentKey(home, b)]; ok {
		t.Fatal("b should drop once saved")
	}
	if _, ok := pruned[MakeLaunchConsentKey("/other", c)]; !ok {
		t.Fatal("other home kept")
	}

	allowed := MergeLaunchConsentIntoAllowed(home, map[LaunchConsentKey]struct{}{
		MakeLaunchConsentKey(home, b): {},
	}, saved)
	if _, ok := allowed[ConsentPairKey(b)]; !ok {
		t.Fatal("merged b")
	}

	wanted, warns, newKeys := SelectSyncWantedSpecs([]ShellHookSpec{a, b, c}, saved, false, home, FixtureAllowlistPath("TESTONLY-home"), nil)
	if len(wanted) != 1 || wanted[0].Command != "TESTONLY-a.sh" {
		t.Fatalf("%v", wanted)
	}
	if len(warns) != 2 || len(newKeys) != 2 {
		t.Fatalf("warns=%v keys=%v", warns, newKeys)
	}
	wanted, _, _ = SelectSyncWantedSpecs([]ShellHookSpec{a, b, c}, saved, true, home, "p", nil)
	if len(wanted) != 3 {
		t.Fatalf("accept all %d", len(wanted))
	}

	reg := RegistrationKeySet(home, []ShellHookSpec{a, c})
	newWire := SelectNewWireSpecs(home, []ShellHookSpec{a, b}, reg)
	if len(newWire) != 1 || newWire[0].Command != "TESTONLY-b.sh" {
		t.Fatalf("%v", newWire)
	}
	keep := RegistrationKeySet(home, []ShellHookSpec{a})
	stale := ComputeStaleRegistrationKeys(home, reg, keep)
	if len(stale) != 1 {
		t.Fatalf("%v", stale)
	}
	ck := ShellHookRegistrationKey(home, c)
	if _, ok := stale[ck]; !ok {
		t.Fatal("c stale")
	}
	left := ForgetHomeRegistrationKeys(home, reg)
	if len(left) != 0 {
		t.Fatalf("%v", left)
	}
	other := RegistrationKeySet("/other", []ShellHookSpec{a})
	for k := range reg {
		other[k] = struct{}{}
	}
	left = ForgetHomeRegistrationKeys(home, other)
	if len(left) != 1 {
		t.Fatalf("%v", left)
	}
	if SyncShouldSuspendRemoval(false, true) != true || SyncShouldSuspendRemoval(true, true) != false {
		t.Fatal("suspend")
	}
}

func TestPlanShellHookSyncAndRecordConsentFixture(t *testing.T) {
	home := "/TESTONLY/home"
	a := ShellHookSpec{Event: "pre_tool_call", Command: "TESTONLY-a.sh"}
	b := ShellHookSpec{Event: "pre_tool_call", Command: "TESTONLY-b.sh"}
	saved := ApprovedPairs([]any{map[string]any{"event": "pre_tool_call", "command": "TESTONLY-a.sh"}})
	launch := map[LaunchConsentKey]struct{}{MakeLaunchConsentKey(home, b): {}}
	reg := RegistrationKeySet(home, []ShellHookSpec{a, b})
	// b removed from config → stale b, prune launch b
	plan := PlanShellHookSync(home, []ShellHookSpec{a}, true, saved, true, launch, reg, false, FixtureAllowlistPath("TESTONLY-home"), nil)
	if len(plan.Wanted) != 1 || plan.SuspendRemoval {
		t.Fatalf("%+v", plan)
	}
	if _, ok := plan.LaunchAfterPrune[MakeLaunchConsentKey(home, b)]; ok {
		t.Fatal("launch b pruned when not configured")
	}
	if len(plan.Stale) != 1 || len(plan.UnregisterInfos) != 1 {
		t.Fatalf("stale=%v infos=%v", plan.Stale, plan.UnregisterInfos)
	}
	if !strings.Contains(plan.UnregisterInfos[0], "TESTONLY-b.sh") {
		t.Fatalf("%v", plan.UnregisterInfos)
	}

	// unreadable allowlist → suspend removal, keep registered
	plan = PlanShellHookSync(home, []ShellHookSpec{a}, true, saved, false, launch, reg, false, "p", nil)
	if !plan.SuspendRemoval || plan.Stale != nil || !strings.Contains(plan.SuspendWarning, "unreadable") {
		t.Fatalf("%+v", plan)
	}

	cfg := map[string]any{
		"hooks": map[string]any{
			"pre_tool_call": []any{
				map[string]any{"command": "TESTONLY-a.sh"},
				map[string]any{"command": "TESTONLY-b.sh"},
			},
		},
		"hooks_auto_accept": false,
	}
	got := RecordConsentFromConfigFixture(cfg, false, false, saved, true, false, nil)
	if len(got) != 2 {
		t.Fatalf("accept_hooks records all: %v", got)
	}
	got = RecordConsentFromConfigFixture(cfg, true, false, saved, true, false, nil)
	if got != nil {
		t.Fatalf("safe worker: %v", got)
	}
}
