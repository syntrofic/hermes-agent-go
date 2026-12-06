package plugins

import (
	"strings"
	"testing"
)

func TestApplyRequestMiddlewareTraceShaping(t *testing.T) {
	req := map[string]any{"model": "TESTONLY-model", "messages": []any{}}
	unchanged := ApplyLLMRequestMiddlewareFixture(req, false, nil)
	if unchanged.Changed || unchanged.Payload["model"] != "TESTONLY-model" || len(unchanged.Trace) != 0 {
		t.Fatalf("%+v", unchanged)
	}
	res := ApplyLLMRequestMiddlewareFixture(req, true, []any{
		"skip",
		map[string]any{"request": "not-a-map"},
		map[string]any{"request": map[string]any{"model": "TESTONLY-rewritten"}, "source": "TESTONLY-plug", "reason": "tune"},
		map[string]any{"request": map[string]any{"model": "TESTONLY-final"}}, // default plugin source
	})
	if !res.Changed || res.Payload["model"] != "TESTONLY-final" || len(res.Trace) != 2 {
		t.Fatalf("%+v", res)
	}
	if res.Trace[0]["source"] != "TESTONLY-plug" || res.Trace[0]["reason"] != "tune" {
		t.Fatalf("%v", res.Trace[0])
	}
	if res.Trace[1]["source"] != "plugin" {
		t.Fatalf("%v", res.Trace[1])
	}
	if res.OriginalPayload["model"] != "TESTONLY-model" {
		t.Fatal("original preserved")
	}

	args := map[string]any{"path": "TESTONLY-a.txt"}
	tool := ApplyToolRequestMiddlewareFixture(args, nil, map[string]any{"path": "TESTONLY-relay.txt"}, false, nil)
	if !tool.Changed || tool.Payload["path"] != "TESTONLY-relay.txt" || tool.Trace[0]["source"] != "nemo_relay" {
		t.Fatalf("%+v", tool)
	}
	tool = ApplyToolRequestMiddlewareFixture(args, nil, map[string]any{"path": "TESTONLY-relay.txt"}, true, []any{
		map[string]any{"args": map[string]any{"path": "TESTONLY-mw.txt"}, "name": "TESTONLY-mw"},
	})
	if tool.Payload["path"] != "TESTONLY-mw.txt" || len(tool.Trace) != 2 || tool.Trace[1]["name"] != "TESTONLY-mw" {
		t.Fatalf("%+v", tool)
	}
	if MiddlewareTraceEntry(map[string]any{})["source"] != "plugin" {
		t.Fatal("default entry")
	}
	err := MiddlewareNextCallTwiceError(LLMExecutionMiddleware, "TESTONLY_cb")
	if !strings.Contains(err, "more than once") || !strings.Contains(err, LLMExecutionMiddleware) {
		t.Fatalf("%q", err)
	}
	if MiddlewareFailureSurface != "Middleware" {
		t.Fatal("surface")
	}
}

func TestHookTimeoutBookkeepingEdges(t *testing.T) {
	st := HookTimeoutState{}
	supp := HookSuppressionKey{HookName: "pre_tool_call", CallbackID: "TESTONLY-cb"}
	gate := HookGateKey{HookSuppressionKey: supp, CallID: "c1"}
	MarkHookRunning(&st, gate)
	if ShouldSkipHookCallback(st, gate, 0) != HookSkipRunningOrSuppressed {
		t.Fatal("running")
	}
	OnHookTimeout(&st, gate, 100)
	if AbandonedCount(st, supp) != 1 {
		t.Fatal("abandoned")
	}
	if ShouldSkipHookCallback(st, gate, 110) != HookSkipRunningOrSuppressed {
		t.Fatal("suppressed after timeout")
	}
	// new call id still suppressed by key
	gate2 := HookGateKey{HookSuppressionKey: supp, CallID: "c2"}
	if ShouldSkipHookCallback(st, gate2, 110) != HookSkipRunningOrSuppressed {
		t.Fatal("supp key")
	}
	if ClearExpiredSuppressions(&st, 200) != 1 {
		t.Fatal("clear")
	}
	if ShouldSkipHookCallback(st, gate2, 200) != HookSkipNone {
		t.Fatal("after clear")
	}
	// reset abandoned then fill to cap
	st.Abandoned = nil
	ids := []string{"TESTONLY-a1", "TESTONLY-a2", "TESTONLY-a3"}
	for _, id := range ids {
		RecordHookAbandoned(&st, HookGateKey{HookSuppressionKey: supp, CallID: id})
	}
	if AbandonedCount(st, supp) != HookMaxAbandonedWorkers {
		t.Fatalf("filled=%d", AbandonedCount(st, supp))
	}
	if ShouldSkipHookCallback(st, gate2, 200) != HookSkipAbandonedCap {
		t.Fatal("cap")
	}
	w := SelectSkipWarning(HookSkipAbandonedCap, "pre_tool_call", "cb", "TESTONLY-mod", AbandonedCount(st, supp))
	if !strings.Contains(w, "abandoned worker") {
		t.Fatalf("%q", w)
	}
	w = SelectSkipWarning(HookSkipRunningOrSuppressed, "pre_tool_call", "cb", "", 0)
	if !strings.Contains(w, "skipped after previous timeout") {
		t.Fatalf("%q", w)
	}
	if SelectSkipWarning(HookSkipNone, "h", "c", "", 0) != "" {
		t.Fatal("none")
	}
	ReleaseHookGate(&st, HookGateKey{HookSuppressionKey: supp, CallID: "TESTONLY-a1"})
	if AbandonedCount(st, supp) != HookMaxAbandonedWorkers-1 {
		t.Fatalf("released count=%d", AbandonedCount(st, supp))
	}
}
