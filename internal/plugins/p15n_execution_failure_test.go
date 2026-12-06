package plugins

import (
	"strings"
	"testing"
)

func TestExecutionNextCallSingleUseGate(t *testing.T) {
	if ExecutionPayloadKey(map[string]any{"request": map[string]any{}}) != "request" {
		t.Fatal("request key")
	}
	if ExecutionPayloadKey(map[string]any{"args": map[string]any{}}) != "args" {
		t.Fatal("args key")
	}
	if !EmptyMiddlewareChainMeansTerminal(0) || EmptyMiddlewareChainMeansTerminal(1) {
		t.Fatal("empty chain")
	}

	frame := &ExecutionFrameState{}
	first := TryNextCall(frame, LLMExecutionMiddleware, "TESTONLY_cb", func() (any, string) {
		return map[string]any{"ok": true}, ""
	})
	if !first.OK || first.Result.(map[string]any)["ok"] != true || !frame.NextSucceeded || !frame.NextCalled {
		t.Fatalf("%+v frame=%+v", first, frame)
	}
	second := TryNextCall(frame, LLMExecutionMiddleware, "TESTONLY_cb", func() (any, string) {
		return "nope", ""
	})
	if second.TwiceError != MiddlewareNextCallTwiceError(LLMExecutionMiddleware, "TESTONLY_cb") {
		t.Fatalf("%+v", second)
	}

	frame2 := &ExecutionFrameState{}
	down := TryNextCall(frame2, ToolExecutionMiddleware, "TESTONLY_cb", func() (any, string) {
		return nil, "TESTONLY-boom"
	})
	if down.DownstreamError != "TESTONLY-boom" || frame2.NextSucceeded || !frame2.NextCalled {
		t.Fatalf("%+v frame=%+v", down, frame2)
	}
	if ResolveExecutionCallbackException(*frame2, true, false) != ExecOutcomePropagateDownstream {
		t.Fatal("propagate downstream")
	}
	if ResolveExecutionCallbackException(ExecutionFrameState{NextSucceeded: true, NextCalled: true}, false, true) != ExecOutcomeReturnCachedNext {
		t.Fatal("cached next")
	}
	if ResolveExecutionCallbackException(ExecutionFrameState{NextCalled: true}, false, true) != ExecOutcomePropagateNextError {
		t.Fatal("propagate next err")
	}
	if ResolveExecutionCallbackException(ExecutionFrameState{}, false, true) != ExecOutcomeSkipToNext {
		t.Fatal("skip")
	}
	if ResolveExecutionCallbackException(ExecutionFrameState{}, false, false) != ExecOutcomeReturnResult {
		t.Fatal("normal return")
	}
}

func TestMiddlewareFailureReportTypography(t *testing.T) {
	reported := map[HookFailureKey]struct{}{}
	kwargs := map[string]any{"args": map[string]any{"path": "TESTONLY-a.txt"}, "tool_name": "write_file", "next_call": nil}
	first, line := DecideHookFailureReport(reported, MiddlewareFailureSurface, ToolExecutionMiddleware,
		"TESTONLY.mod", "wrap", "wrap", "TypeError", "missing tool_data", kwargs)
	if !first || !strings.Contains(line, "Middleware 'tool_execution'") || !strings.Contains(line, "middleware provides:") {
		t.Fatalf("first=%v line=%q", first, line)
	}
	if !strings.Contains(line, "args") || !strings.Contains(line, "next_call") || !strings.Contains(line, "tool_name") {
		t.Fatalf("keys %q", line)
	}
	first, line = DecideHookFailureReport(reported, MiddlewareFailureSurface, ToolExecutionMiddleware,
		"TESTONLY.mod", "wrap", "wrap", "TypeError", "missing tool_data", kwargs)
	if first || !strings.Contains(line, "raised again") {
		t.Fatalf("repeat first=%v line=%q", first, line)
	}
	// Event / Hook surfaces
	ev := ReportHookFailureLines(EventFailureSurface, "on_session_start", "cb", "boom", map[string]any{}, true)
	if !strings.Contains(ev, "Event 'on_session_start'") || !strings.Contains(ev, "event provides: no fields") {
		t.Fatalf("%q", ev)
	}
	hk := ReportHookFailureLines(HookFailureSurface, "pre_tool_call", "cb", "x", map[string]any{"a": 1}, false)
	if hk != HookFailureAgainDebug("Hook", "pre_tool_call", "cb", "x") {
		t.Fatalf("%q", hk)
	}
	ClearHookFailuresReported(reported)
	if len(reported) != 0 {
		t.Fatal("cleared")
	}
}
