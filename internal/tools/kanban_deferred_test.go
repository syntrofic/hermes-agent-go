package tools

import (
	"strings"
	"testing"
)

func TestDeferredKanbanBoardRoutingUsesAssemblyScope(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HERMES_HOME", dir)
	t.Setenv("HERMES_KANBAN_HOME", dir)
	t.Setenv("HERMES_KANBAN_TASK", "")
	t.Setenv("HERMES_KANBAN_BOARD", "default")
	t.Setenv("HERMES_KANBAN_DB", "")
	t.Setenv("HERMES_KANBAN_CLAIM_LOCK", "")
	t.Setenv("HERMES_KANBAN_RUN_ID", "")
	t.Setenv("HERMES_DELEGATED_CHILD_CONTEXT", "")
	env := Env{ValidNames: []string{"tool_call", "tool_search", "tool_describe"}, Cwd: dir, Home: dir, HermesHome: dir, State: NewSessionState()}
	assembly := AssembleToolNames([]string{"terminal", "kanban_list"}, map[string]any{
		"tools": map[string]any{"tool_search": map[string]any{"enabled": true, "defer": []any{"kanban_list"}}},
	})
	env.Assembly = &assembly
	got := asMap(t, ToolCall(map[string]any{"name": "kanban_list", "arguments": map[string]any{}}, env))
	if got["error"] != nil {
		t.Fatalf("deferred board tool refused: %#v", got)
	}
	if _, ok := got["tasks"]; !ok {
		t.Fatalf("board tool did not execute: %#v", got)
	}
	env.Assembly.Deferred = nil
	if got := Dispatch("kanban_list", `{}`, env); !strings.Contains(got, "does not exist") {
		t.Fatalf("out-of-scope board tool executed: %s", got)
	}
}
