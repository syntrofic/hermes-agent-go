package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
)

// Tool is one MCP tools/list entry (wire name is unsanitized; registry uses PrefixedToolName).
type Tool struct {
	Name         string         `json:"name"`
	Description  string         `json:"description,omitempty"`
	InputSchema  map[string]any `json:"inputSchema"`
	Capabilities []string       `json:"capabilities,omitempty"`
}

// Session is a connected MCP server (stdio, HTTP/SSE, or mock). Close releases the transport.
type Session struct {
	inventory   inventory
	Name        string
	Tools       []Tool
	ProfileHome string

	list    func(context.Context) ([]Tool, error)
	call    func(context.Context, string, map[string]any) (string, error)
	callRaw func(context.Context, string, map[string]any) (CallToolRawResult, error)
	close   func() error
}

func (s *Session) Close() error {
	if s == nil || s.close == nil {
		return nil
	}
	return s.close()
}

func (s *Session) ListTools(ctx context.Context) ([]Tool, error) {
	if s == nil {
		return nil, fmt.Errorf("%s", NotConnectedError(""))
	}
	if s.list != nil {
		tools, err := s.list(ctx)
		if err != nil {
			return nil, err
		}
		s.Tools = tools
		return tools, nil
	}
	return s.Tools, nil
}

func (s *Session) CallTool(ctx context.Context, toolName string, args map[string]any) (string, error) {
	if s == nil || s.call == nil {
		return "", fmt.Errorf("%s", NotConnectedError(sName(s)))
	}
	return s.call(ctx, toolName, args)
}

// CallToolRaw returns the structured tools/call response, including images,
// structuredContent and the MCP isError flag. JSON-RPC transport failures are
// returned as errors, while an in-band MCP tool failure is preserved in
// CallToolRawResult.IsError.
func (s *Session) CallToolRaw(ctx context.Context, toolName string, args map[string]any) (CallToolRawResult, error) {
	if s == nil || s.callRaw == nil {
		return CallToolRawResult{}, fmt.Errorf("%s", NotConnectedError(sName(s)))
	}
	return s.callRaw(ctx, toolName, args)
}

func sName(s *Session) string {
	if s == nil {
		return ""
	}
	return s.Name
}

type route struct {
	server string
	tool   string
}

// Runtime is a process-local catalog of connected MCP servers used by tool_call.
type Runtime struct {
	mu        sync.Mutex
	sessions  map[string]*Session
	routes    map[string]route
	config    any
	delegated bool
	sessionID string
}

func NewRuntime() *Runtime {
	return &Runtime{sessions: map[string]*Session{}, routes: map[string]route{}}
}

func (r *Runtime) Add(s *Session) {
	if r == nil || s == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sessions == nil {
		r.sessions = map[string]*Session{}
		r.routes = map[string]route{}
	}
	r.dropLocked(s.Name)
	r.sessions[s.Name] = s
	for _, t := range s.Tools {
		r.routes[PrefixedToolName(s.Name, t.Name)] = route{server: s.Name, tool: t.Name}
	}
}

// SetProfileHome selects the cache profile for sessions that were connected
// before a turn opened its profile-scoped runtime view.
func (r *Runtime) SetProfileHome(profileHome string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, sess := range r.sessions {
		if sess != nil {
			sess.ProfileHome = profileHome
		}
	}
	if cfg, err := config.LoadUser(filepath.Join(profileHome, "config.yaml")); err == nil && cfg != nil {
		r.config = cfg
	}
}

// SetImagePolicy scopes native image preparation to the current turn.
func (r *Runtime) SetImagePolicy(cfg any, delegated bool) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.config = cfg
	r.delegated = delegated
	r.sessionID = ""
}

// SetSessionID scopes per-image repeat accounting to the active session.
func (r *Runtime) SetSessionID(sessionID string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sessionID = sessionID
}

func (r *Runtime) dropLocked(name string) {
	if old, ok := r.sessions[name]; ok {
		_ = old.Close()
		delete(r.sessions, name)
	}
	for k, rt := range r.routes {
		if rt.server == name {
			delete(r.routes, k)
		}
	}
}

func (r *Runtime) PrefixedNames() []string {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	names := make([]string, 0, len(r.routes))
	for n := range r.routes {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func (r *Runtime) StartedServers() []string {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	names := make([]string, 0, len(r.sessions))
	for n, s := range r.sessions {
		if s != nil {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	return names
}

func (r *Runtime) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for name := range r.sessions {
		r.dropLocked(name)
	}
}

// CallMCP implements tools.MCPCaller. handled is false for unknown mcp__ names
// so tool_call keeps official unknown-deferred typography.
func (r *Runtime) CallMCP(name string, args map[string]any) (string, bool) {
	text, handled, _ := r.CallMCPMultimodal(name, args)
	return text, handled
}

// CallMCPMultimodal preserves native image blocks from an MCP result while
// CallMCP exposes the same envelope through its existing string return type.
func (r *Runtime) CallMCPMultimodal(name string, args map[string]any) (string, bool, bool) {
	if r == nil || !strings.HasPrefix(name, ToolNamePrefix) {
		return "", false, false
	}
	r.mu.Lock()
	rt, ok := r.routes[name]
	sess := r.sessions[rt.server]
	r.mu.Unlock()
	if !ok {
		return "", false, false
	}
	if sess == nil {
		return toolErrorJSON(NotConnectedError(rt.server)), true, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	raw, err := sess.CallToolRaw(ctx, rt.tool, args)
	if err != nil {
		return toolErrorJSON(SanitizeError(err.Error())), true, false
	}
	if countImageParts(raw.Content) == 0 {
		text, renderErr := raw.RenderText()
		if renderErr != nil {
			return toolErrorJSON(SanitizeError(renderErr.Error())), true, false
		}
		return text, true, false
	}
	text, renderErr := raw.RenderText()
	if renderErr != nil {
		return toolErrorJSON(SanitizeError(renderErr.Error())), true, false
	}
	r.mu.Lock()
	cfg, delegated, sessionID := r.config, r.delegated, r.sessionID
	r.mu.Unlock()
	return EncodeNativeImagesWithBudgetAndSession(sess.ProfileHome, text, raw.Content, cfg, sessionID, delegated), true, true
}

func toolErrorJSON(msg string) string {
	b, err := json.Marshal(map[string]string{"error": msg})
	if err != nil {
		return `{"error": "MCP call failed"}`
	}
	// Official json.dumps spacing.
	var out strings.Builder
	inStr, esc := false, false
	for i := 0; i < len(b); i++ {
		c := b[i]
		if inStr {
			out.WriteByte(c)
			if esc {
				esc = false
			} else if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if c == '"' {
			inStr = true
			out.WriteByte(c)
			continue
		}
		if c == ':' {
			out.WriteString(": ")
			continue
		}
		if c == ',' {
			out.WriteString(", ")
			continue
		}
		out.WriteByte(c)
	}
	return out.String()
}

// Connect opens a validated server: HTTP/SSE via ConnectHTTP, else stdio after
// official security validation. getenv is typically os.Getenv.
func Connect(ctx context.Context, s Server, getenv func(string) string) (*Session, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	rendered := Interpolate(s, getenv)
	if issues := SpawnIssues(s, getenv); len(issues) > 0 {
		return nil, fmt.Errorf("%s", strings.Join(issues, "; "))
	}
	if rendered.HasURL {
		return ConnectHTTP(ctx, rendered, getenv)
	}
	if strings.TrimSpace(rendered.Command) == "" {
		return nil, fmt.Errorf("MCP server '%s' is missing a stdio command", rendered.Name)
	}
	rendered.ProfileHome = s.ProfileHome
	return connectStdio(ctx, rendered)
}
