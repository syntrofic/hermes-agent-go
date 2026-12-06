package plugins

import (
	"strings"
	"testing"
)

func TestValidHooksUnknownWarning(t *testing.T) {
	if len(ValidHooks) != 50 {
		t.Fatalf("count %d", len(ValidHooks))
	}
	if !IsValidHookName("pre_llm_call") || IsValidHookName("not_a_hook") {
		t.Fatal("membership")
	}
	names := SortedValidHookNames()
	if len(names) != 50 || names[0] != "agent_loop_stopped" {
		t.Fatalf("%v", names[:3])
	}
	warn := UnknownHookWarning("TESTONLY-plug", "not_a_hook")
	if !strings.HasPrefix(warn, "Plugin 'TESTONLY-plug' registered unknown hook 'not_a_hook' (valid: ") ||
		!strings.Contains(warn, "pre_llm_call") || !strings.HasSuffix(warn, ")") {
		t.Fatalf("%q", warn)
	}
	if PluginRegisteredDebug("TESTONLY-plug", "hook", "pre_tool_call") !=
		"Plugin TESTONLY-plug registered hook: pre_tool_call" {
		t.Fatal("debug")
	}
}

func TestPreLlmCallResultShapes(t *testing.T) {
	eff := InterpretPreLlmCallResult(map[string]any{"action": "block", "message": "  stop  "})
	if eff.Kind != PreLlmBlock || eff.Message != "stop" {
		t.Fatalf("%+v", eff)
	}
	eff = InterpretPreLlmCallResult(map[string]any{"action": "block", "message": "  "})
	if eff.Kind != PreLlmIgnore {
		t.Fatal("empty block ignored")
	}
	eff = InterpretPreLlmCallResult(map[string]any{"context": "note"})
	if eff.Kind != PreLlmContext || eff.Context != "note" {
		t.Fatalf("%+v", eff)
	}
	eff = InterpretPreLlmCallResult("plain")
	if eff.Kind != PreLlmContext || eff.Context != "plain" {
		t.Fatalf("%+v", eff)
	}
	joined, blocks := CollectPreLlmCallEffects([]any{
		map[string]any{"context": "a"},
		map[string]any{"action": "block", "message": "no"},
		"b",
		map[string]any{"action": "block", "message": ""},
	})
	if joined != "a\n\nb" || len(blocks) != 1 || blocks[0] != "no" {
		t.Fatalf("%q %v", joined, blocks)
	}
	parsed := ParsePreLlmCallShellShape(map[string]any{"action": "block", "message": "x"})
	if parsed["action"] != "block" || parsed["message"] != "x" {
		t.Fatalf("%v", parsed)
	}
	parsed = ParsePreLlmCallShellShape(map[string]any{"decision": "block"})
	if parsed["message"] != DefaultShellHookBlockMessage {
		t.Fatalf("%v", parsed)
	}
	parsed = ParsePreLlmCallShellShape(map[string]any{"context": "ctx"})
	if parsed["context"] != "ctx" {
		t.Fatalf("%v", parsed)
	}
	if SystemPromptSectionIDError() == "" {
		t.Fatal("id err")
	}
}
