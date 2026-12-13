package tools

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Official tools/toolsets.py _HERMES_CORE_TOOLS (v0.23.6). Directly listed
// tools must not be invoked through tool_call.
var hermesCoreTools = map[string]bool{
	"web_search": true, "web_extract": true,
	"terminal": true, "process_manage": true,
	"read_file": true, "write_file": true, "patch": true, "search_files": true,
	"vision_analyze": true, "image_generate": true,
	"skills_list": true, "skill_view": true, "skill_manage": true,
	"browser_exec": true, "browser_cdp": true, "browser_dialog": true, "browser_vault": true,
	"text_to_speech": true,
	"todo_list":      true, "memory": true,
	"session_search": true,
	"clarify":        true,
	"execute_code":   true, "delegate_task": true,
	"cronjob_manage": true,
	"kanban_show":    true, "kanban_list": true,
	"kanban_complete": true, "kanban_block": true, "kanban_request_review": true,
	"kanban_request_changes": true, "kanban_heartbeat": true,
	"kanban_comment": true, "kanban_create": true, "kanban_link": true,
	"kanban_unblock": true, "kanban_attach": true, "kanban_attach_url": true, "kanban_attachments": true,
	"computer_use": true, "manage_connections": true,
}

var toolCallBridges = map[string]bool{
	"tool_search": true, "tool_describe": true, "tool_call": true,
}

const connectorNamePrefix = "connectors__"
const echoArgsMaxChars = 1500

func toolCallError(msg string) string {
	return officialJSON(map[string]any{"error": msg})
}

type toolCallEntry struct {
	Name string
	Args map[string]any
}

func normalizeToolCallEntries(args map[string]any) (entries []toolCallEntry, errMsg string) {
	rawCalls, hasCalls := args["calls"]
	if !hasCalls || rawCalls == nil {
		name := strings.TrimSpace(argString(args, "name", ""))
		if name == "" {
			return nil, "tool_call requires 'calls' (an array of {name, arguments})"
		}
		rawCalls = []any{map[string]any{"name": args["name"], "arguments": args["arguments"]}}
	}
	if s, ok := rawCalls.(string); ok {
		var parsed any
		if err := json.Unmarshal([]byte(s), &parsed); err != nil {
			return nil, "tool_call 'calls' is not valid JSON: " + err.Error()
		}
		rawCalls = parsed
	}
	if m, ok := rawCalls.(map[string]any); ok {
		rawCalls = []any{m}
	}
	list, ok := rawCalls.([]any)
	if !ok || len(list) == 0 {
		return nil, "tool_call 'calls' must be a non-empty array of {name, arguments}"
	}
	for i, raw := range list {
		m, ok := raw.(map[string]any)
		if !ok {
			return nil, fmt.Sprintf("tool_call calls[%d] must be an object with 'name' and 'arguments'", i)
		}
		name := strings.TrimSpace(argString(m, "name", ""))
		if name == "" {
			return nil, fmt.Sprintf("tool_call calls[%d] requires a 'name'", i)
		}
		if toolCallBridges[name] {
			return nil, fmt.Sprintf("tool_call cannot invoke '%s' (it is itself a bridge tool)", name)
		}
		rawArgs := m["arguments"]
		if rawArgs == nil {
			rawArgs = map[string]any{}
		}
		if s, ok := rawArgs.(string); ok {
			if strings.TrimSpace(s) == "" {
				rawArgs = map[string]any{}
			} else {
				var parsed any
				if err := json.Unmarshal([]byte(s), &parsed); err != nil {
					return nil, fmt.Sprintf("tool_call calls[%d].arguments is not valid JSON: %s", i, err.Error())
				}
				rawArgs = parsed
			}
		}
		am, ok := rawArgs.(map[string]any)
		if !ok {
			return nil, fmt.Sprintf("tool_call calls[%d].arguments must be an object", i)
		}
		entries = append(entries, toolCallEntry{Name: name, Args: am})
	}
	return entries, ""
}

func localBatchError(entries []toolCallEntry) string {
	first := entries[0]
	argsJSON, _ := json.Marshal(first.Args)
	args := string(argsJSON)
	if args == "null" || args == "" {
		args = "{}"
	}
	if len(args) > echoArgsMaxChars {
		args = "{...}"
	}
	nameJSON, _ := json.Marshal(first.Name)
	retry := `{"calls":[{"name":` + string(nameJSON) + `,"arguments":` + args + `}]}`
	remaining := ""
	if len(entries) > 1 {
		remaining = fmt.Sprintf(" then issue the remaining %d call(s) as separate tool_call invocations", len(entries)-1)
	}
	return fmt.Sprintf("tool_call takes exactly one entry for local tools; you sent %d. Retry with only: %s%s. Only connectors__ names may be batched together.",
		len(entries), retry, remaining)
}

func notDeferrableError(name string, session []string) string {
	listed := listedToolSet(session)
	if hermesCoreTools[name] || listed[name] {
		if session != nil && !listed[name] && !containsString(session, name) {
			// session provided and name absent: official unavailable_in_session_reason
			// is a longer message; we still must not say "call it directly".
			return fmt.Sprintf("'%s' is not available in this session.", name)
		}
		return fmt.Sprintf("'%s' is a directly-listed tool, not a deferred one. Call it directly instead of via tool_call.", name)
	}
	return fmt.Sprintf("'%s' is not a known tool name. Deferred tools must be invoked through tool_call by the exact name tool_search returns (e.g. mcp__<server>__{tool}). Use tool_search to find the exact name.", name)
}

func containsString(ss []string, n string) bool {
	for _, s := range ss {
		if s == n {
			return true
		}
	}
	return false
}

func listedToolSet(session []string) map[string]bool {
	out := map[string]bool{}
	if len(session) > 0 {
		for _, n := range session {
			out[n] = true
		}
		return out
	}
	for _, n := range DefaultOneshotNames {
		out[n] = true
	}
	return out
}

// ToolCall is the deferral bridge (official resolve_underlying_call + re-dispatch).
// MCP / plugin__ / connectors__ go through injectable hosts; core/listed tools refuse.
func ToolCall(args map[string]any, env Env) string {
	entries, errMsg := normalizeToolCallEntries(args)
	if errMsg != "" {
		return toolCallError(errMsg)
	}
	session := env.ValidNames
	if len(entries) > 1 {
		for _, e := range entries {
			if !strings.HasPrefix(e.Name, connectorNamePrefix) {
				return toolCallError(localBatchError(entries))
			}
		}
	}
	if strings.HasPrefix(entries[0].Name, connectorNamePrefix) {
		if env.Connectors == nil {
			return toolCallError("Connector tools are not available in this session. Grant access with manage_connections, then retry with the connectors__ name tool_search returns.")
		}
		calls := make([]ConnectorCall, len(entries))
		for i, e := range entries {
			calls[i] = ConnectorCall{Name: e.Name, Args: e.Args}
		}
		return env.Connectors.CallConnectors(calls)
	}
	name := entries[0].Name
	listed := listedToolSet(session)
	if env.Assembly != nil && !containsString(env.Assembly.Visible, name) &&
		!containsString(env.Assembly.Deferred, name) && hermesCoreTools[name] {
		return toolCallError(notDeferrableError(name, session))
	}
	if env.MCP != nil && strings.HasPrefix(name, "mcp__") {
		if multimodal, ok := env.MCP.(MCPMultimodalCaller); ok {
			if result, handled, _ := multimodal.CallMCPMultimodal(name, entries[0].Args); handled {
				return result
			}
		}
		if result, ok := env.MCP.CallMCP(name, entries[0].Args); ok {
			return result
		}
	}
	if env.Plugin != nil && strings.HasPrefix(name, "plugin__") {
		if result, ok := env.Plugin.CallPlugin(name, entries[0].Args); ok {
			return result
		}
	}
	// Core tools explicitly deferred by this prompt's catalog are reachable
	// only through its bridge. Never infer grants from schema availability.
	if allowedDeferred(env, name) {
		return callDeferred(name, entries[0].Args, env)
	}
	if hermesCoreTools[name] || listed[name] || !isDeferrableName(name, listed) {
		return toolCallError(notDeferrableError(name, session))
	}
	// Deferrable but no host handled it (unknown MCP/plugin name).
	return toolCallError(notDeferrableError(name, session))
}

func isDeferrableName(name string, listed map[string]bool) bool {
	if toolCallBridges[name] || hermesCoreTools[name] || listed[name] {
		return false
	}
	// MCP/plugin tools would be deferrable; we have no live catalog yet.
	return strings.HasPrefix(name, "mcp__") || strings.HasPrefix(name, "plugin__")
}
