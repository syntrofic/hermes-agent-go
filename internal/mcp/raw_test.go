package mcp

import (
	"context"
	"encoding/json"
	"testing"
)

func TestCallToolRawPreservesStructuredResult(t *testing.T) {
	want := CallToolRawResult{
		Content: []ContentPart{
			{Type: "text", Text: "captured"},
			{Type: "image", Data: "iVBORw0KGgo=", MIME: "image/png"},
		},
		StructuredContent: map[string]any{"ok": true, "count": float64(2)},
		IsError:           true,
	}
	sess := ConnectMock("capture", []Tool{{Name: "capture"}}, func(context.Context, string, map[string]any) (string, error) {
		raw, err := json.Marshal(want)
		return string(raw), err
	})
	got, err := sess.CallToolRaw(context.Background(), "capture", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Content) != 2 || got.Content[1].Data != want.Content[1].Data || got.Content[1].MIME != "image/png" {
		t.Fatalf("content %#v", got.Content)
	}
	if !got.IsError || got.StructuredContent["ok"] != true {
		t.Fatalf("result %#v", got)
	}
	if rendered, err := renderRawCallResult(got); err == nil || rendered != "" {
		t.Fatalf("rendered result %q, %v", rendered, err)
	}
}

func TestMockRawCallKeepsOrdinaryJSONAsText(t *testing.T) {
	for _, body := range []string{`{"value":1}`, `[1,2]`, `plain`} {
		sess := ConnectMock("echo", []Tool{{Name: "echo"}}, func(context.Context, string, map[string]any) (string, error) {
			return body, nil
		})
		got, err := sess.CallToolRaw(context.Background(), "echo", nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Content) != 1 || got.Content[0].Text != body {
			t.Fatalf("body=%q result=%#v", body, got)
		}
	}
}

func TestToolsFromRPCPreservesCapabilities(t *testing.T) {
	tools, err := toolsFromRPC(context.Background(), func(_ context.Context, method string, params any) (json.RawMessage, error) {
		if method != "tools/list" {
			t.Fatalf("method %q", method)
		}
		return json.RawMessage(`{"tools":[{"name":"scroll","description":"Scroll the target","inputSchema":{"type":"object","properties":{"y":{"type":"integer"}}},"capabilities":["input.scroll.coordinates","accessibility.element_tokens"]}]}`), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 1 || tools[0].Name != "scroll" || tools[0].Description != "Scroll the target" || tools[0].InputSchema["type"] != "object" {
		t.Fatalf("tools %#v", tools)
	}
	if len(tools[0].Capabilities) != 2 || tools[0].Capabilities[0] != "input.scroll.coordinates" || tools[0].Capabilities[1] != "accessibility.element_tokens" {
		t.Fatalf("capabilities %#v", tools[0].Capabilities)
	}
}
