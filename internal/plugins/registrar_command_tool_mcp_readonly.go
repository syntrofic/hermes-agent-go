package plugins

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// NormalizeSlashCommandName mirrors register_command name cleaning:
// lower, strip, lstrip("/"), spaces → "-".
func NormalizeSlashCommandName(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	s = strings.TrimLeft(s, "/")
	return strings.ReplaceAll(s, " ", "-")
}

// EmptyCommandNameWarning is register_command's empty-name skip typography.
func EmptyCommandNameWarning(pluginName string) string {
	return fmt.Sprintf("Plugin '%s' tried to register a command with an empty name.", pluginName)
}

// CommandConflictsBuiltinWarning is register_command's built-in clash typography.
func CommandConflictsBuiltinWarning(pluginName, clean string) string {
	return fmt.Sprintf(
		"Plugin '%s' tried to register command '/%s' which conflicts with a built-in command. Skipping.",
		pluginName, clean)
}

// AdmitRegisterCommand validates/normalizes a slash command name against a
// fixture set of built-in or retired names. Does not register.
// ok=false with skipWarning set means the registrar would return None.
func AdmitRegisterCommand(pluginName, name string, builtinOrRetired map[string]struct{}) (clean, skipWarning string, ok bool) {
	clean = NormalizeSlashCommandName(name)
	if clean == "" {
		return "", EmptyCommandNameWarning(pluginName), false
	}
	if _, hit := builtinOrRetired[clean]; hit {
		return clean, CommandConflictsBuiltinWarning(pluginName, clean), false
	}
	return clean, "", true
}

// ResolveCommandArgumentMode mirrors register_command's argument_mode selection.
// Allowed: options|text|mixed; else "text" when hint non-empty, else "".
func ResolveCommandArgumentMode(argumentMode, argsHint string) string {
	switch argumentMode {
	case "options", "text", "mixed":
		return argumentMode
	}
	if strings.TrimSpace(argsHint) != "" {
		return "text"
	}
	return ""
}

// ResolveCommandBusyPolicy mirrors register_command: only "dispatch" sticks.
func ResolveCommandBusyPolicy(busyPolicy string) string {
	if busyPolicy == "dispatch" {
		return "dispatch"
	}
	return ""
}

// ToolOverrideAllowed is _tool_override_allowed over fixtures: bundled → true;
// else PluginCapabilityGranted(entry, "tools.override"). No config load.
func ToolOverrideAllowed(bundled bool, entry map[string]any) bool {
	if bundled {
		return true
	}
	return PluginCapabilityGranted(entry, "tools.override")
}

// ToolOverrideDeniedError is PluginToolOverrideError typography.
func ToolOverrideDeniedError(pluginName, toolName, pluginID string) string {
	return fmt.Sprintf(
		"Plugin %s cannot override built-in tool %s. Set plugins.entries.%s.allow_tool_override: true "+
			"in config.yaml to allow this plugin to replace built-in tools.",
		pyQuote(pluginName), pyQuote(toolName), pluginID)
}

// ShadowGlobalToolWarning is register_tool's non-override shadow skip typography.
func ShadowGlobalToolWarning(pluginName, toolName string) string {
	return fmt.Sprintf("Plugin %s tried to shadow global tool %s without override=True",
		pluginName, toolName)
}

// ShouldSkipShadowGlobalTool is true when previous is absent, override is false,
// and a global entry already claims the name (fixture flags).
func ShouldSkipShadowGlobalTool(previousPresent, override, globalEntryPresent bool) bool {
	return !previousPresent && !override && globalEntryPresent
}

// RegisteredToolDebug is register_tool's debug typography.
func RegisteredToolDebug(pluginName, toolName string, override bool) string {
	suffix := ""
	if override {
		suffix = " (override)"
	}
	return fmt.Sprintf("Plugin %s registered tool: %s%s", pluginName, toolName, suffix)
}

// MCPAllowlistDeniedError is call_mcp's PermissionError typography (no call).
func MCPAllowlistDeniedError(pluginName, server, pluginID string) string {
	return fmt.Sprintf(
		"Plugin %s is not allowed to call MCP server %s. Add it to "+
			"plugins.entries.%s.mcp_allowlist in config.yaml to grant access (default is no MCP access).",
		pyQuote(pluginName), pyQuote(server), pluginID)
}

// ParseMCPAllowlist extracts mcp_allowlist from a fixture plugin settings entry.
// Missing/non-list → nil (default-deny).
func ParseMCPAllowlist(entry map[string]any) []string {
	if entry == nil {
		return nil
	}
	raw, ok := entry["mcp_allowlist"]
	if !ok {
		return nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		out = append(out, fmt.Sprint(item))
	}
	return out
}

// MCPServerAllowed reports whether server is in the fixture allowlist.
func MCPServerAllowed(allowlist []string, server string) bool {
	for _, s := range allowlist {
		if s == server {
			return true
		}
	}
	return false
}

// ClampMCPCallTimeout mirrors call_mcp timeout clamp: bad → 30; then [1, 600].
func ClampMCPCallTimeout(raw any) float64 {
	var t float64
	switch v := raw.(type) {
	case float64:
		t = v
	case float32:
		t = float64(v)
	case int:
		t = float64(v)
	case int64:
		t = float64(v)
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return 30
		}
		t = parsed
	default:
		return 30
	}
	if t < 1 {
		return 1
	}
	if t > 600 {
		return 600
	}
	return t
}

// MCPResultCharCap is official _MCP_RESULT_CHAR_CAP.
const MCPResultCharCap = 65536

const mcpTruncationMarker = "… [truncated]"

// TruncateMCPResultRaw applies the char-cap + marker (no MCP call).
func TruncateMCPResultRaw(raw string) (out string, truncated bool) {
	if len(raw) <= MCPResultCharCap {
		return raw, false
	}
	return raw[:MCPResultCharCap] + mcpTruncationMarker, true
}

// NormalizeMCPEnvelope mirrors _mcp_envelope over a fixture raw string/any.
// Does not call MCP. truncated flag is set when the char cap applied.
func NormalizeMCPEnvelope(raw any) map[string]any {
	var s string
	switch v := raw.(type) {
	case nil:
		s = ""
	case string:
		s = v
	default:
		s = fmt.Sprint(v)
	}
	s, truncated := TruncateMCPResultRaw(s)
	var parsed any
	if err := json.Unmarshal([]byte(s), &parsed); err != nil {
		parsed = nil
	}
	var envelope map[string]any
	if m, ok := parsed.(map[string]any); ok {
		if _, hasErr := m["error"]; hasErr {
			envelope = map[string]any{"ok": false, "error": m["error"]}
		} else if _, hasResult := m["result"]; hasResult {
			envelope = map[string]any{"ok": true, "result": m["result"]}
			if sc, ok := m["structuredContent"]; ok {
				envelope["structuredContent"] = sc
			}
		}
	}
	if envelope == nil {
		result := parsed
		if result == nil {
			result = s
		}
		envelope = map[string]any{"ok": true, "result": result}
	}
	if truncated {
		envelope["truncated"] = true
	}
	return envelope
}
