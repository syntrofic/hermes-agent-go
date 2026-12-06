package plugins

import (
	"strings"
	"testing"
)

func TestHasMiddlewareHasHookAndCompose(t *testing.T) {
	mw := CallbackBag{
		ToolRequestMiddleware: {"TESTONLY-mw1"},
		LLMRequestMiddleware:  {},
	}
	hooks := CallbackBag{
		"pre_tool_call": {"TESTONLY-h1", "TESTONLY-h2"},
	}
	if !HasMiddleware(mw, ToolRequestMiddleware, false) || HasMiddleware(mw, LLMRequestMiddleware, false) {
		t.Fatal("middleware presence")
	}
	if HasMiddleware(mw, ToolRequestMiddleware, true) {
		t.Fatal("safe worker mw")
	}
	if !HasHook(hooks, "pre_tool_call", false) || HasHook(hooks, "post_tool_call", false) {
		t.Fatal("hooks")
	}
	if HasHook(hooks, "pre_tool_call", true) {
		t.Fatal("safe worker hook")
	}
	if MiddlewareCallbackCount(mw, ToolRequestMiddleware) != 1 {
		t.Fatal("count")
	}
	if !ShouldShortCircuitRequestMiddleware(mw, LLMRequestMiddleware, false) {
		t.Fatal("short circuit empty")
	}
	if ShouldShortCircuitRequestMiddleware(mw, ToolRequestMiddleware, false) {
		t.Fatal("no short circuit")
	}
	if !SafeWorkerMiddlewareInvokeReturnsEmpty(true) {
		t.Fatal("safe invoke empty")
	}

	comp := ComposeMiddlewareInvokeResults("args", map[string]any{"path": "TESTONLY-a.txt"}, []any{
		nil,
		"skip-non-dict-handled-as-result",
		map[string]any{"args": map[string]any{"path": "TESTONLY-b.txt"}, "source": "TESTONLY-plug"},
		map[string]any{"args": map[string]any{"path": "TESTONLY-c.txt"}},
	})
	if len(comp.Results) != 3 || comp.ComposedPayload["path"] != "TESTONLY-c.txt" {
		t.Fatalf("%+v", comp)
	}
	comp2 := ComposeMiddlewareInvokeResults("", nil, []any{nil, 1})
	if len(comp2.Results) != 1 || comp2.ComposedPayload != nil {
		t.Fatalf("%+v", comp2)
	}
}

func TestPlanDispatchEventAndSubscriptionEdges(t *testing.T) {
	plan := PlanDispatchEvent("TESTONLY-plug:ping", 2, 0, 0, false)
	if plan.Scheduled != 2 || !plan.WouldEnqueue || plan.PendingAfter != 1 {
		t.Fatalf("%+v", plan)
	}
	plan = PlanDispatchEvent("TESTONLY-plug:ping", 0, 0, 0, false)
	if !plan.NoSubscribers || plan.Scheduled != 0 {
		t.Fatalf("%+v", plan)
	}
	plan = PlanDispatchEvent("TESTONLY-plug:ping", 1, EventEmitDepthCap, 0, false)
	if !plan.Dropped || !strings.Contains(plan.DropWarning, "recursion cap") {
		t.Fatalf("%+v", plan)
	}
	plan = PlanDispatchEvent("TESTONLY-plug:ping", 1, 0, EventPendingCap, false)
	if !plan.Dropped || !strings.Contains(plan.DropWarning, "pending budget") {
		t.Fatalf("%+v", plan)
	}
	plan = PlanDispatchEvent("TESTONLY-plug:ping", 1, 0, 0, true)
	if !plan.Dropped || !strings.Contains(plan.DropWarning, "pending budget") {
		t.Fatalf("queue full: %+v", plan)
	}

	subs := AppendEventSubscription(nil, "TESTONLY-plug:ping", "owner-a", "TESTONLY-cb1")
	subs = AppendEventSubscription(subs, "TESTONLY-plug:ping", "owner-b", "TESTONLY-cb2")
	if CountSubscribers(subs, "TESTONLY-plug:ping") != 2 {
		t.Fatal("count")
	}
	if !SubscriberStillActive(subs, "TESTONLY-plug:ping", "owner-a", "TESTONLY-cb1") {
		t.Fatal("active")
	}
	subs, n := RemovePluginSubscriptions(subs, "owner-a")
	if n != 1 || SubscriberStillActive(subs, "TESTONLY-plug:ping", "owner-a", "TESTONLY-cb1") {
		t.Fatalf("removed n=%d", n)
	}
	if EventDeliveryGenerationMismatch(1, 2) != true || EventDeliveryGenerationMismatch(3, 3) {
		t.Fatal("generation")
	}
	pending := MarkEventPendingDelta(nil, 7, 1)
	if pending[7] != 1 {
		t.Fatal("inc")
	}
	pending = MarkEventPendingDelta(pending, 7, -1)
	if _, ok := pending[7]; ok {
		t.Fatal("cleared")
	}
}
