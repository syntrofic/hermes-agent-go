package plugins

import (
	"testing"
)

func TestPreGatewayDispatchShapes(t *testing.T) {
	eff := InterpretPreGatewayDispatchResult(map[string]any{"action": "skip", "reason": "denied"})
	if eff.Action != PreGatewaySkip || eff.Reason != "denied" {
		t.Fatalf("%+v", eff)
	}
	eff = InterpretPreGatewayDispatchResult(map[string]any{"action": "rewrite", "text": "hi"})
	if eff.Action != PreGatewayRewrite || eff.Text != "hi" {
		t.Fatalf("%+v", eff)
	}
	eff = InterpretPreGatewayDispatchResult(map[string]any{"action": "rewrite", "text": 1})
	if eff.Action != PreGatewayIgnore {
		t.Fatal("non-str rewrite ignored")
	}
	eff = InterpretPreGatewayDispatchResult(map[string]any{"action": "allow"})
	if eff.Action != PreGatewayAllow {
		t.Fatal("allow")
	}

	out, text, reason := ApplyPreGatewayDispatchResults([]any{
		"ignore",
		map[string]any{"action": "rewrite", "text": "new"},
		map[string]any{"action": "skip", "reason": "late"},
	})
	if out != PreGatewayRewritten || text != "new" || reason != nil {
		t.Fatalf("%v %q %v", out, text, reason)
	}
	out, _, reason = ApplyPreGatewayDispatchResults([]any{
		map[string]any{"action": "skip", "reason": "nope"},
	})
	if out != PreGatewayDrop || reason != "nope" {
		t.Fatalf("%v %v", out, reason)
	}
	info := PreGatewayDispatchSkipInfo("denied", "telegram", "c1")
	if info != "pre_gateway_dispatch skip: reason=denied platform=telegram chat=c1" {
		t.Fatalf("%q", info)
	}
	if PreGatewayDispatchSkipInfo(nil, "", "") !=
		"pre_gateway_dispatch skip: reason=<nil> platform=unknown chat=unknown" {
		t.Fatal(PreGatewayDispatchSkipInfo(nil, "", ""))
	}
	if PreGatewayDispatchInvocationFailed("boom") !=
		"pre_gateway_dispatch invocation failed: boom" {
		t.Fatal("invoke fail")
	}
}

func TestPreVerifyContinueDialects(t *testing.T) {
	msg, ok := ParsePreVerifyContinue(map[string]any{"action": "continue", "message": " keep going "})
	if !ok || msg != "keep going" {
		t.Fatalf("%q %v", msg, ok)
	}
	msg, ok = ParsePreVerifyContinue(map[string]any{"decision": "block", "reason": "retry"})
	if !ok || msg != "retry" {
		t.Fatalf("claude dialect %q", msg)
	}
	if _, ok := ParsePreVerifyContinue(map[string]any{"action": "continue", "message": "  "}); ok {
		t.Fatal("empty message")
	}
	first, ok := FirstPreVerifyContinueMessage([]any{
		"x",
		map[string]any{"action": "allow"},
		map[string]any{"action": "continue", "message": "first"},
		map[string]any{"action": "continue", "message": "second"},
	})
	if !ok || first != "first" {
		t.Fatalf("%q", first)
	}
	shell := ParsePreVerifyShellShape(map[string]any{"decision": "block", "reason": "r"})
	if shell["action"] != "continue" || shell["message"] != "r" {
		t.Fatalf("%v", shell)
	}
}
