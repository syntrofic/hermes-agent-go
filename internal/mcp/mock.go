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
