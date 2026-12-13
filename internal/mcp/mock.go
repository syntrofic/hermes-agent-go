package mcp

import (
	"context"
	"encoding/json"
	"fmt"
)

// MockCall is a test/in-process handler for one mock tool.
type MockCall func(ctx context.Context, name string, args map[string]any) (string, error)

// ConnectMock builds an in-process session. It never opens a network connection.
func ConnectMock(name string, tools []Tool, call MockCall) *Session {
	copied := append([]Tool(nil), tools...)
	return &Session{
		Name:  name,
		Tools: copied,
		list: func(context.Context) ([]Tool, error) {
			return append([]Tool(nil), copied...), nil
		},
		call: func(ctx context.Context, toolName string, args map[string]any) (string, error) {
			if call == nil {
				return "", fmt.Errorf("mock MCP tool %q has no handler", toolName)
			}
			return call(ctx, toolName, args)
		},
		callRaw: func(ctx context.Context, toolName string, args map[string]any) (CallToolRawResult, error) {
			if call == nil {
				return CallToolRawResult{}, fmt.Errorf("mock MCP tool %q has no handler", toolName)
			}
			text, err := call(ctx, toolName, args)
			if err != nil {
				return CallToolRawResult{}, err
			}
			var fields map[string]json.RawMessage
			if json.Unmarshal([]byte(text), &fields) == nil {
				_, content := fields["content"]
				_, structured := fields["structuredContent"]
				_, isError := fields["isError"]
				if content || structured || isError {
					var result CallToolRawResult
					if err := json.Unmarshal([]byte(text), &result); err == nil {
						return result, nil
					}
				}
			}
			return CallToolRawResult{Content: []ContentPart{{Type: "text", Text: text}}}, nil
		},
		close: func() error { return nil },
	}
}

// EchoCall is a local fixture: returns JSON of the arguments. Used only in tests.
func EchoCall(_ context.Context, _ string, args map[string]any) (string, error) {
	if args == nil {
		args = map[string]any{}
	}
	b, err := json.Marshal(args)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
