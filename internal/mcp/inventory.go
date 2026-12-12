package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

type rpcRequest func(context.Context, string, any) (json.RawMessage, error)

type inventory struct {
	rpc          rpcRequest
	capabilities map[string]any
}

func (i *inventory) initialize(ctx context.Context, rpc rpcRequest, params any) error {
	raw, err := rpc(ctx, "initialize", params)
	if err != nil {
		return err
	}
	var init struct {
		Capabilities map[string]any `json:"capabilities"`
	}
	if err = json.Unmarshal(raw, &init); err != nil {
		return err
	}
	i.rpc, i.capabilities = rpc, init.Capabilities
	return nil
}

// Keep the connection alive until all pages have been consumed. A hostile or
// broken server must not trap an interactive probe in an unbounded cursor loop.
func listCollection(ctx context.Context, rpc rpcRequest, kind string) ([]json.RawMessage, error) {
	var items []json.RawMessage
	seen := map[string]bool{}
	params := map[string]any{}
	for len(seen) < 256 {
		raw, err := rpc(ctx, kind+"/list", params)
		if err != nil {
			return nil, err
		}
		var result map[string]json.RawMessage
		if json.Unmarshal(raw, &result) != nil {
			return nil, errors.New("invalid MCP inventory response")
		}
		var page []json.RawMessage
		if v, ok := result[kind]; ok && json.Unmarshal(v, &page) != nil {
			return nil, errors.New("invalid MCP " + kind + " list")
		}
		if len(items)+len(page) > 65536 {
			return nil, errors.New("MCP inventory too large")
		}
		items = append(items, page...)
		var cursor string
		if data := result["nextCursor"]; len(data) > 0 && json.Unmarshal(data, &cursor) != nil {
			return nil, errors.New("invalid MCP cursor")
		}
		if cursor == "" {
			return items, nil
		}
		if seen[cursor] {
			return nil, errors.New("repeated MCP cursor")
		}
		seen[cursor] = true
		params["cursor"] = cursor
	}
	return nil, errors.New("too many MCP pages")
}

func toolsFromRPC(ctx context.Context, rpc rpcRequest) ([]Tool, error) {
	items, err := listCollection(ctx, rpc, "tools")
	if err != nil {
		return nil, err
	}
	out := make([]Tool, 0, len(items))
	for _, raw := range items {
		var t Tool
		if err = json.Unmarshal(raw, &t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}

func (s *Session) InventoryCounts(ctx context.Context, promptsEnabled, resourcesEnabled bool) (prompts, resources int) {
	if s == nil || s.inventory.rpc == nil {
		return 0, 0
	}
	count := func(kind string) int {
		if (kind == "prompts" && !promptsEnabled) || (kind == "resources" && !resourcesEnabled) || (s.inventory.capabilities != nil && s.inventory.capabilities[kind] == nil) {
			return 0
		}
		items, _ := listCollection(ctx, s.inventory.rpc, kind)
		return len(items)
	}
	return count("prompts"), count("resources")
}

func (r *Runtime) ToolCount(serverName string) int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if sess := r.sessions[serverName]; sess != nil {
		return len(sess.Tools)
	}
	return 0
}

// A profile-local token must never follow a server renamed or redirected in
// config.yaml. Older tokens without an audience need one fresh authorization.
func (t *TokenStorage) BoundAccessToken(serverName, resource string) string {
	info, err := os.Lstat(t.TokensPath())
	if err != nil || !info.Mode().IsRegular() || info.Size() > 2<<20 {
		return ""
	}
	data, err := os.ReadFile(t.TokensPath())
	if err != nil {
		return ""
	}
	var payload map[string]any
	if json.Unmarshal(data, &payload) != nil || payload["hermes_server"] != serverName || payload["hermes_resource"] != resource {
		return ""
	}
	if ts, ok := payload["expires_at"].(float64); ok && ts <= float64(time.Now().Unix()) {
		return ""
	}
	tok, _ := payload["access_token"].(string)
	if strings.ContainsAny(tok, "\r\n") {
		return ""
	}
	return tok
}

func addOAuthToken(s Server, headers map[string]string) error {
	if s.Auth != "oauth" || hasHeaderFold(headers, "authorization") {
		return nil
	}
	store := NewTokenStorage(s.Name)
	if s.ProfileHome != "" {
		store = TokenStorageAt(s.ProfileHome, s.Name)
	}
	token := store.BoundAccessToken(s.Name, s.URL)
	if token == "" {
		return fmt.Errorf("OAuth authentication required — no token found.")
	}
	headers["Authorization"] = "Bearer " + token
	return nil
}
