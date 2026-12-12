package mcpadmin

import (
	"context"
	"errors"

	"github.com/syntrofic/hermes-agent-go/internal/mcp"
)

// BrowserLogin is the CLI's interactive variant of the RPC callback flow.
// The caller owns browser launch and output, so scripts can supply a manual
// opener and tests never need to touch a real browser or authorization server.
func (p Scope) BrowserLogin(ctx context.Context, name string, open func(string)) ([]mcp.Tool, error) {
	flows := &Flows{}
	defer flows.Close()
	out, err := flows.Start(ctx, p, name, "")
	if err != nil {
		return nil, err
	}
	flows.mu.Lock()
	f := flows.sessions[txt(out["session_id"])]
	flows.mu.Unlock()
	if f == nil {
		return nil, errors.New("OAuth session not found or expired")
	}
	open(txt(out["auth_url"]))
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-f.ctx.Done():
	}
	flows.mu.Lock()
	defer flows.mu.Unlock()
	if f.status != "approved" {
		if f.cause != "" {
			return nil, errors.New(f.cause)
		}
		return nil, errors.New("MCP authorization timed out")
	}
	tools := make([]mcp.Tool, 0, len(f.tools))
	for _, tool := range f.tools {
		tools = append(tools, mcp.Tool{Name: txt(tool["name"]), Description: txt(tool["description"])})
	}
	return tools, nil
}
