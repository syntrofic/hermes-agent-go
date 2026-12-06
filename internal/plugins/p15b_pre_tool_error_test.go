package plugins

import (
	"strings"
	"testing"
)

func TestParsePreToolCallDialectsAndResolve(t *testing.T) {
	got := ParsePreToolCallShellShape(map[string]any{"action": "block", "message": "nope"})
	if got["action"] != "block" || got["message"] != "nope" {
		t.Fatalf("%v", got)
	}
	got = ParsePreToolCallShellShape(map[string]any{"decision": "block", "reason": "r"})
	if got["message"] != "r" {
		t.Fatalf("%v", got)
	}
	got = ParsePreToolCallShellShape(map[string]any{"action": "modify", "args": map[string]any{"x": 1}})
	if got["action"] != "modify" {
		t.Fatalf("%v", got)
	}
	got = ParsePreToolCallShellShape(map[string]any{"action": "approve", "message": " pls ", "rule_key": " k "})
	if got["message"] != "pls" || got["rule_key"] != "k" {
		t.Fatalf("%v", got)
	}
	// Claude decision:approve is NOT mapped
	if ParsePreToolCallShellShape(map[string]any{"decision": "approve"}) != nil {
		t.Fatal("decision approve ignored")
	}

	d := ResolvePreToolCallDirective([]any{
		map[string]any{"action": "modify", "args": map[string]any{"a": 1}},
		map[string]any{"action": "approve", "message": "ask"},
		map[string]any{"action": "block", "message": "veto"},
	}, map[string]any{"a": 0, "b": 2})
	if d.Action != "block" || d.Message != "veto" || d.ModifiedArgs["a"] != 1 || d.ModifiedArgs["b"] != 2 {
		t.Fatalf("%+v", d)
	}
	d = ResolvePreToolCallDirective([]any{
		map[string]any{"action": "approve", "message": "first", "rule_key": "r1"},
		map[string]any{"action": "approve", "message": "second"},
		map[string]any{"action": "block"}, // missing message ignored
	}, nil)
	if d.Action != "approve" || d.Message != "first" || d.RuleKey != "r1" {
		t.Fatalf("%+v", d)
	}
	if ToolWhitelistDeniedMessage("demo") != "Tool 'demo' denied" {
		t.Fatal("whitelist")
	}
}

func TestSanitizeApiErrorClassification(t *testing.T) {
	if _, ok := ParseFailoverReasonName(" Rate_Limit "); !ok {
		t.Fatal("reason")
	}
	if _, ok := ParseFailoverReasonName("not-a-reason"); ok {
		t.Fatal("bad")
	}
	winner, skipped := SanitizeApiErrorClassification([]any{
		map[string]any{"reason": "nope"},
		map[string]any{"reason": "timeout", "retryable": true, "message": "  hi  ", "should_compress": 1},
		map[string]any{"reason": "auth", "message": "lose"},
	})
	if winner["reason"] != "timeout" || winner["retryable"] != true || winner["message"] != "hi" || skipped != 1 {
		t.Fatalf("%v skipped=%d", winner, skipped)
	}
	long := strings.Repeat("x", 600)
	winner, _ = SanitizeApiErrorClassification([]any{
		map[string]any{"reason": "unknown", "message": long},
	})
	if len(winner["message"].(string)) != 500 {
		t.Fatal("cap")
	}
	if SkippedApiErrorClassificationsWarning(2) !=
		"transform_api_error_classification: skipped 2 valid classification(s) after the first result in registration order won (run-all-then-pick-first)" {
		t.Fatal("warn")
	}
}
