package plugins

import (
	"fmt"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/mcp"
)

// MCPToolPrefix is official plugins_activation_live._tool_prefix:
// mcp__<sanitized-server>__. Pure naming — no MCP connect.
func MCPToolPrefix(server string) string {
	return mcp.ToolNamePrefix + mcp.SanitizeNameComponent(server) + "__"
}

// LiveNotice is official live_notice over a fixture activation map.
// Empty when nothing is live. No MCP connect / no gateway / no import.
func LiveNotice(activation map[string]any) string {
	if activation == nil {
		return ""
	}
	live, _ := activation["live_now"].(map[string]any)
	if live == nil {
		live = map[string]any{}
	}
	servers := asAnySlice(live["mcp_servers"])
	skills := asAnySlice(live["skills"])
	if len(servers) == 0 && len(skills) == 0 {
		return ""
	}
	name, _ := activation["name"].(string)
	if name == "" {
		name, _ = activation["key"].(string)
	}
	lines := []string{
		fmt.Sprintf("[System note: plugin %s was installed and is live in this chat now (a Hermes note, not tool output).", name),
	}
	for _, skill := range skills {
		sm, ok := skill.(map[string]any)
		if !ok {
			continue
		}
		sname, _ := sm["name"].(string)
		lines = append(lines, fmt.Sprintf("- Skill %s: load it with skill_view.", sname))
	}
	anyConnected := false
	for _, server := range servers {
		sm, ok := server.(map[string]any)
		if !ok {
			continue
		}
		sname, _ := sm["name"].(string)
		if connected, _ := sm["connected"].(bool); connected {
			anyConnected = true
			nTools := 0
			switch t := sm["tools"].(type) {
			case []any:
				nTools = len(t)
			case []string:
				nTools = len(t)
			}
			lines = append(lines, fmt.Sprintf("- MCP server %s: %d tools, %s*.", sname, nTools, MCPToolPrefix(sname)))
		} else {
			errMsg, _ := sm["error"].(string)
			if errMsg == "" {
				errMsg = "unknown error"
			}
			lines = append(lines, fmt.Sprintf("- MCP server %s: not connected (%s).", sname, errMsg))
		}
	}
	if anyConnected {
		lines = append(lines, "Its MCP tools are deferred: find them with tool_search, read one with tool_describe, run it with tool_call.")
	}
	deferred, _ := activation["deferred"].(map[string]any)
	if deferred == nil {
		deferred = map[string]any{}
	}
	var later []string
	if tools := deferredLen(deferred["tools"]); tools > 0 {
		later = append(later, fmt.Sprintf("%d Python tools", tools))
	}
	if prompt := deferredLen(deferred["prompt"]); prompt > 0 {
		later = append(later, fmt.Sprintf("%d prompt sections", prompt))
	}
	if len(later) > 0 {
		lines = append(lines, "Next session: "+strings.Join(later, ", ")+".")
	}
	return strings.Join(lines, "\n") + "]"
}

func deferredLen(v any) int {
	switch t := v.(type) {
	case []any:
		return len(t)
	case []string:
		return len(t)
	default:
		return 0
	}
}

func asAnySlice(v any) []any {
	switch t := v.(type) {
	case []any:
		return t
	case []string:
		out := make([]any, len(t))
		for i, s := range t {
			out[i] = s
		}
		return out
	case []map[string]any:
		out := make([]any, len(t))
		for i, m := range t {
			out[i] = m
		}
		return out
	default:
		return nil
	}
}
