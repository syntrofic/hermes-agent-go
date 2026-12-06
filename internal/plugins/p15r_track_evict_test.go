package plugins

import (
	"strings"
	"testing"
)

func TestPlanTrackRegistrationAndCallback(t *testing.T) {
	reg, own, order := PlanTrackRegistration(nil, nil, "tool", "demo", "TESTONLY-plug", false)
	if reg == nil || !reg.Active() || reg.Persistent || len(order) != 1 || order[0] != reg {
		t.Fatalf("%v %v %v", reg, own, order)
	}
	if len(own["TESTONLY-plug"]) != 1 {
		t.Fatal("ownership")
	}
	// Persistent skips registration_order.
	preg, own2, order2 := PlanTrackRegistration(own, order, "tool", "auth", "TESTONLY-plug", true)
	if !preg.Persistent || len(order2) != 1 || order2[0] != reg {
		t.Fatalf("persistent order %+v", order2)
	}
	if len(own2["TESTONLY-plug"]) != 2 {
		t.Fatal("own append")
	}
	// Original maps unchanged.
	if len(own["TESTONLY-plug"]) != 1 || len(order) != 1 {
		t.Fatal("immutability")
	}

	prefix := NormalizeContextReferencePrefix("  PrefX  ")
	if prefix != "prefx" {
		t.Fatalf("%q", prefix)
	}
	owned := []*PluginRegistration{
		NewPluginRegistration("context_reference", "prefx", "TESTONLY-plug", nil),
	}
	if ContextReferenceShouldReclaim(owned, "prefx") {
		t.Fatal("live claim")
	}
	owned[0].Dispose()
	if !ContextReferenceShouldReclaim(owned, "prefx") {
		t.Fatal("disposed reclaim")
	}
	if !ContextReferenceShouldReclaim(nil, "prefx") {
		t.Fatal("empty reclaim")
	}

	bag, admit := PlanTrackCallback(nil, "TESTONLY-plug", "middleware", ToolRequestMiddleware, "TESTONLY-cb1", ValidMiddleware)
	if admit.Warning != "" || !strings.Contains(admit.Debug, "registered middleware") {
		t.Fatalf("%+v", admit)
	}
	if len(bag[ToolRequestMiddleware]) != 1 || bag[ToolRequestMiddleware][0] != "TESTONLY-cb1" {
		t.Fatalf("%v", bag)
	}
	bag2, admit2 := PlanTrackCallback(bag, "TESTONLY-plug", "middleware", "bogus", "TESTONLY-cb2", ValidMiddleware)
	if admit2.Warning == "" || !strings.Contains(admit2.Warning, "unknown middleware") {
		t.Fatalf("%+v", admit2)
	}
	if len(bag2["bogus"]) != 1 || len(bag[ToolRequestMiddleware]) != 1 {
		t.Fatal("append/immutability")
	}
}

func TestRegistrarTypographyAndPlanEvict(t *testing.T) {
	w := WrongTypeRegisterWarning("TESTONLY-plug", "a", "memory provider", "MemoryProvider")
	if w != "Plugin 'TESTONLY-plug' tried to register a memory provider that does not inherit from MemoryProvider. Ignoring." {
		t.Fatalf("%q", w)
	}
	if RefuseRegisterError("TESTONLY-plug", "an empty tool name") !=
		"Plugin 'TESTONLY-plug' tried to register an empty tool name." {
		t.Fatal("refuse")
	}
	if OnUnloadMustBeCallableError() != "on_unload callback must be callable" {
		t.Fatal("on_unload")
	}
	if SpawnTaskExpectsCoroutineError() != "spawn_task expects a coroutine" {
		t.Fatal("spawn")
	}

	keep := NewPluginRegistration("tool", "auth", "TESTONLY-a", nil, WithPersistent(true))
	stale := NewPluginRegistration("tool", "old", "TESTONLY-b", nil, WithPersistent(true))
	plan := PlanEvictStalePersistent([]*PluginRegistration{keep, stale}, []*PluginRegistration{keep})
	if len(plan.Stale) != 1 || plan.Stale[0] != stale {
		t.Fatalf("%+v", plan)
	}
	if len(plan.InfoLines) != 1 || !strings.Contains(plan.InfoLines[0], "tool/old") ||
		!strings.Contains(plan.InfoLines[0], "TESTONLY-b") {
		t.Fatalf("%v", plan.InfoLines)
	}
	empty := PlanEvictStalePersistent([]*PluginRegistration{keep}, []*PluginRegistration{keep})
	if len(empty.Stale) != 0 || len(empty.InfoLines) != 0 {
		t.Fatalf("%+v", empty)
	}
}
