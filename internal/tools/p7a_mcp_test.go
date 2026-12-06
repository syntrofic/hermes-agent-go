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

type mockPlugin struct{ result string }

func (m mockPlugin) CallPlugin(name string, args map[string]any) (string, bool) {
	if name == "plugin__demo__echo" {
		return m.result, true
	}
	return "", false
}

type mockConnectors struct{}

func (mockConnectors) CallConnectors(calls []ConnectorCall) string {
	return officialJSON(map[string]any{"ok": true, "count": len(calls), "first": calls[0].Name})
}

func TestToolCallPluginAndConnectors(t *testing.T) {
	got := ToolCall(map[string]any{"name": "plugin__demo__echo", "arguments": map[string]any{"x": 1}}, Env{
		Plugin: mockPlugin{result: "TESTONLY-plugin-ok"},
	})
	if got != "TESTONLY-plugin-ok" {
		t.Fatalf("plugin: %s", got)
	}
	got = ToolCall(map[string]any{"name": "plugin__missing__x", "arguments": map[string]any{}}, Env{
		Plugin: mockPlugin{result: "nope"},
	})
	if !strings.Contains(got, "not a known tool name") {
		t.Fatalf("plugin miss: %s", got)
	}
	got = ToolCall(map[string]any{"name": "connectors__gmail__list", "arguments": map[string]any{}}, Env{})
	if !strings.Contains(got, "Connector tools are not available") {
		t.Fatalf("connectors unavailable: %s", got)
	}
	got = ToolCall(map[string]any{"calls": []any{
		map[string]any{"name": "connectors__gmail__list", "arguments": map[string]any{}},
		map[string]any{"name": "connectors__slack__post", "arguments": map[string]any{"text": "hi"}},
	}}, Env{Connectors: mockConnectors{}})
	if !strings.Contains(got, "connectors__gmail__list") || !strings.Contains(got, `"count": 2`) {
		t.Fatalf("connector batch: %s", got)
	}
}
