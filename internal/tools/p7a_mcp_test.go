package tools

import (
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/mcp"
)

func TestToolCallMCPDispatchAndUnknown(t *testing.T) {
	// No runtime: official unknown typography is unchanged.
	got := ToolCall(map[string]any{"name": "mcp__echo__echo", "arguments": map[string]any{"text": "x"}}, Env{})
	if !strings.Contains(got, "'mcp__echo__echo' is not a known tool name") {
		t.Fatalf("unknown typography without runtime: %s", got)
	}

	rt := mcp.NewRuntime()
	defer rt.Close()
	rt.Add(mcp.ConnectMock("echo", []mcp.Tool{{Name: "echo"}}, mcp.EchoCall))
	got = ToolCall(map[string]any{
		"name":      "mcp__echo__echo",
		"arguments": map[string]any{"text": "hello-fixture"},
	}, Env{MCP: rt})
	if !strings.Contains(got, "hello-fixture") {
		t.Fatalf("dispatch: %s", got)
	}

	got = ToolCall(map[string]any{"name": "mcp__other__nope", "arguments": map[string]any{}}, Env{MCP: rt})
	if !strings.Contains(got, "'mcp__other__nope' is not a known tool name") {
		t.Fatalf("catalog miss typography: %s", got)
	}

	got = ToolCall(map[string]any{"name": "plugin__x__y", "arguments": map[string]any{}}, Env{MCP: rt})
	if !strings.Contains(got, "'plugin__x__y' is not a known tool name") {
		t.Fatalf("plugin stays not dispatched: %s", got)
	}
}
