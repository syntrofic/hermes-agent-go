package plugins

import (
	"strings"
	"testing"
)

func TestPlanEmitEventAndAdmitSubscribe(t *testing.T) {
	plan := PlanEmitEvent("TESTONLY-plug", "ping", true, 2, 0, 0, false)
	if !plan.Admitted || plan.Qualified != "TESTONLY-plug:ping" {
		t.Fatalf("%+v", plan)
	}
	if plan.Dispatch.Scheduled != 2 || !plan.Dispatch.WouldEnqueue {
		t.Fatalf("dispatch %+v", plan.Dispatch)
	}

	plan = PlanEmitEvent("TESTONLY-plug", "hermes:x", true, 1, 0, 0, false)
	if plan.Admitted || !strings.Contains(plan.ErrorText, "prefix is reserved") {
		t.Fatalf("%+v", plan)
	}
	if !strings.Contains(plan.Warning, "namespaced/reserved") {
		t.Fatalf("warn %q", plan.Warning)
	}

	plan = PlanEmitEvent("TESTONLY-plug", "", true, 1, 0, 0, false)
	if plan.Admitted || !strings.Contains(plan.ErrorText, "non-empty event name") {
		t.Fatalf("%+v", plan)
	}

	plan = PlanEmitEvent("TESTONLY-plug", "ping", false, 1, 0, 0, false)
	if plan.Admitted || plan.ErrorText != EmitPayloadTypeError("TESTONLY-plug") {
		t.Fatalf("%+v", plan)
	}

	plan = PlanEmitEvent("TESTONLY-plug", "ping", true, 0, 0, 0, false)
	if !plan.Admitted || !plan.Dispatch.NoSubscribers {
		t.Fatalf("no subs %+v", plan)
	}
	plan = PlanEmitEvent("TESTONLY-plug", "ping", true, 1, EventEmitDepthCap, 0, false)
	if !plan.Admitted || !plan.Dispatch.Dropped {
		t.Fatalf("depth %+v", plan.Dispatch)
	}

	ok, err := AdmitSubscribeEvent("TESTONLY-plug", "TESTONLY-plug:ping")
	if !ok || err != "" {
		t.Fatalf("%v %q", ok, err)
	}
	ok, err = AdmitSubscribeEvent("TESTONLY-plug", "")
	if ok || err != SubscribeRequiresEventError("TESTONLY-plug") {
		t.Fatalf("%v %q", ok, err)
	}
	ok, err = AdmitSubscribeEvent("TESTONLY-plug", nil)
	if ok || !strings.Contains(err, "non-empty event name") {
		t.Fatalf("%v %q", ok, err)
	}
}

func TestPlanDeliverEventAndIdlePredicate(t *testing.T) {
	if EventQueueMaxsize != 64 || EventPendingCap != 64 {
		t.Fatal("queue maxsize")
	}
	subs := []EventSubscription{
		{Owner: "owner-a", CallbackID: "TESTONLY-cb1"},
		{Owner: "owner-b", CallbackID: "TESTONLY-cb2"},
		{Owner: "owner-c", CallbackID: "TESTONLY-cb3"},
	}
	env := BuildQueuedEventEnvelope("TESTONLY-plug:ping", subs, 3, 7)
	if env.Depth != 4 || env.Generation != 7 || len(env.Subscriptions) != 3 {
		t.Fatalf("%+v", env)
	}
	// Snapshot independence.
	subs[0].CallbackID = "TESTONLY-mutated"
	if env.Subscriptions[0].CallbackID != "TESTONLY-cb1" {
		t.Fatal("snapshot")
	}

	live := AppendEventSubscription(nil, "TESTONLY-plug:ping", "owner-a", "TESTONLY-cb1")
	live = AppendEventSubscription(live, "TESTONLY-plug:ping", "owner-b", "TESTONLY-cb2")
	live = AppendEventSubscription(live, "TESTONLY-plug:ping", "owner-c", "TESTONLY-cb3")

	drop := PlanDeliverEvent(env, 8, live, 0, -1)
	if !drop.SilentDrop || len(drop.WouldInvoke) != 0 {
		t.Fatalf("silent %+v", drop)
	}

	full := PlanDeliverEvent(env, 7, live, 2, -1)
	if full.SilentDrop || full.AbortedMidLoop || full.SkippedUnload != 0 {
		t.Fatalf("%+v", full)
	}
	if len(full.WouldInvoke) != 3 || full.DepthSetTo != 4 || full.DepthRestoreTo != 2 {
		t.Fatalf("%+v", full)
	}

	// owner-b unloaded after enqueue.
	live2, _ := RemovePluginSubscriptions(live, "owner-b")
	partial := PlanDeliverEvent(env, 7, live2, 0, -1)
	if partial.SkippedUnload != 1 || len(partial.WouldInvoke) != 2 {
		t.Fatalf("%+v", partial)
	}
	if partial.WouldInvoke[0] != "TESTONLY-cb1" || partial.WouldInvoke[1] != "TESTONLY-cb3" {
		t.Fatalf("%v", partial.WouldInvoke)
	}

	// Mid-loop generation bump after first still-active pass.
	mid := PlanDeliverEvent(env, 7, live, 1, 1)
	if !mid.AbortedMidLoop || len(mid.WouldInvoke) != 1 || mid.WouldInvoke[0] != "TESTONLY-cb1" {
		t.Fatalf("mid %+v", mid)
	}

	if BumpEventGeneration(7) != 8 {
		t.Fatal("bump")
	}
	pending := MarkEventPendingDelta(nil, 7, 2)
	if IsEventGenerationIdle(pending, 7) {
		t.Fatal("busy")
	}
	pending = MarkEventPendingDelta(pending, 7, -1)
	if IsEventGenerationIdle(pending, 7) {
		t.Fatal("still busy")
	}
	pending = MarkEventPendingDelta(pending, 7, -1)
	if !IsEventGenerationIdle(pending, 7) {
		t.Fatal("idle")
	}
	if !IsEventGenerationIdle(nil, 0) || !IsEventGenerationIdle(map[int]int{}, 3) {
		t.Fatal("missing key idle")
	}
}
