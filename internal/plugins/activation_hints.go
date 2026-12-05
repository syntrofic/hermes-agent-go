package plugins

import (
	"fmt"
	"sort"
	"strings"
)

// RepoNameFromURL is official plugins_cmd._repo_name_from_url.
func RepoNameFromURL(url string) string {
	name := strings.TrimSuffix(strings.TrimRight(url, "/"), ".git")
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	if strings.Contains(name, ":") {
		name = name[strings.LastIndex(name, ":")+1:]
		if i := strings.LastIndex(name, "/"); i >= 0 {
			name = name[i+1:]
		}
	}
	return name
}

// DesktopFolderName is official plugins_cmd_inspect._desktop_folder_name:
// last real subdir segment (skip "." / "desktop"), else repo name from URL.
// Naming only — no git / no clone / no install.
func DesktopFolderName(gitURL, subdir string) string {
	parts := []string{}
	for _, p := range strings.Split(strings.ReplaceAll(subdir, `\`, "/"), "/") {
		if p == "" || p == "." || p == "desktop" {
			continue
		}
		parts = append(parts, p)
	}
	if len(parts) > 0 {
		return parts[len(parts)-1]
	}
	return RepoNameFromURL(gitURL)
}

// GatewayReloadHint is official gateway_reload_hint. Pure typography over a
// fixture answer map (nil = no gateway answered). No gateway probe / no RPC.
func GatewayReloadHint(answer map[string]any, name string) string {
	if answer != nil {
		if reloaded, _ := answer["reloaded"].(bool); reloaded {
			return fmt.Sprintf("The running gateway reloaded its plugins and unloaded %s; platform hooks it already "+
				"wired up stay until a gateway restart (hermes gateway restart).", name)
		}
		errMsg, _ := answer["error"].(string)
		if errMsg == "" {
			errMsg = "no reason given"
		}
		return fmt.Sprintf("The running gateway refused to reload its plugins: %s.\n"+
			"Only the saved config changed; restart the gateway serving this profile to apply it:\n"+
			"  hermes gateway restart", errMsg)
	}
	return "No running gateway answered. If one is running, restart it for this to take effect:\n" +
		"  hermes gateway restart"
}

var restartLines = map[string]string{
	"gateway": "  hermes gateway restart",
	"backend": "  quit and reopen the Hermes desktop app (or restart hermes dashboard)",
}

// DependencyRestartHint is official dependency_restart_hint with an explicit
// installedInSelectedEnv flag (no environment probe).
func DependencyRestartHint(missing, processes []string, installedInSelectedEnv bool) string {
	deps := strings.Join(missing, ", ")
	var restartParts []string
	for _, p := range processes {
		if line, ok := restartLines[p]; ok {
			restartParts = append(restartParts, line)
		}
	}
	restart := strings.Join(restartParts, "\n")
	if installedInSelectedEnv {
		return fmt.Sprintf("Its Python dependencies (%s) were installed after the running gateway or dashboard "+
			"started, and a running process never switches dependency environments. Restart them to "+
			"load the plugin:\n%s", deps, restart)
	}
	return fmt.Sprintf("Its Python dependencies (%s) are not installed. Run hermes pm repair, then restart:\n%s",
		deps, restart)
}

// ActivationHint is official activation_hint over a fixture result map.
// gatewayPresent replaces _gateway_present() (no pid/service probe).
func ActivationHint(result map[string]any, gatewayPresent bool) string {
	if result == nil {
		return ""
	}
	act, _ := result["activation"].(map[string]any)
	if act == nil {
		act = map[string]any{}
	}
	live, _ := act["live_now"].(map[string]any)
	if live == nil {
		live = map[string]any{}
	}
	var lines []string
	mcpServers, _ := live["mcp_servers"].([]any)
	var connected []map[string]any
	for _, s := range mcpServers {
		m, ok := s.(map[string]any)
		if !ok {
			continue
		}
		if c, _ := m["connected"].(bool); c {
			connected = append(connected, m)
		}
	}
	skills, _ := live["skills"].([]any)
	if len(skills) == 0 {
		if ss, ok := live["skills"].([]string); ok {
			for _, s := range ss {
				skills = append(skills, s)
			}
		}
	}
	if len(connected) > 0 || len(skills) > 0 {
		tools := 0
		for _, s := range connected {
			switch t := s["tools"].(type) {
			case []any:
				tools += len(t)
			case []string:
				tools += len(t)
			}
		}
		lines = append(lines, fmt.Sprintf("Live in open chats now: %d MCP tools, %d skills.", tools, len(skills)))
	}
	for _, s := range mcpServers {
		m, ok := s.(map[string]any)
		if !ok {
			continue
		}
		if c, _ := m["connected"].(bool); c {
			continue
		}
		errMsg, _ := m["error"].(string)
		if errMsg == "" {
			errMsg = "unknown error"
		}
		name, _ := m["name"].(string)
		lines = append(lines, fmt.Sprintf("MCP server %s not connected: %s", name, errMsg))
	}
	hasActivationDetails := len(lines) > 0
	if be, ok := result["backend_error"].(string); ok && be != "" {
		lines = append([]string{fmt.Sprintf("Dashboard / Desktop backend activation failed: %s. Restart that backend to load the plugin.", be)}, lines...)
	}
	if missing := asStringSlice(act["missing_dependencies"]); len(missing) > 0 {
		procs := asStringSlice(act["missing_in"])
		return strings.Join(append(lines, DependencyRestartHint(missing, procs, false)), "\n")
	}
	if err, ok := act["load_error"].(string); ok && err != "" {
		return strings.Join(append(lines, fmt.Sprintf("The updated provider plugin failed to load (%s); the previous version keeps serving.", err)), "\n")
	}
	gatewayReloaded, _ := result["gateway_reloaded"].(bool)
	if !gatewayReloaded {
		if hasActivationDetails || !gatewayPresent {
			return strings.Join(lines, "\n")
		}
		return strings.Join(append(lines, "Restart the gateway for the plugin to take effect:\n  hermes gateway restart"), "\n")
	}
	now, _ := act["activated_now"].(map[string]any)
	deferred, _ := act["deferred"].(map[string]any)
	var parts []string
	if len(now) > 0 {
		nowLabels := map[string]string{"provider": "model provider (new sessions use this version)"}
		var keys []string
		for k := range now {
			keys = append(keys, k)
		}
		keys = sortedStrings(keys)
		var labels []string
		for _, k := range keys {
			if lab, ok := nowLabels[k]; ok {
				labels = append(labels, lab)
			} else {
				labels = append(labels, k)
			}
		}
		parts = append(parts, "active in the running gateway now: "+strings.Join(labels, ", "))
	}
	if len(deferred) > 0 {
		labelsMap := map[string]string{
			"tools": "tools (next session)", "prompt": "system prompt (next session)",
			"mcp_servers": "MCP servers (next session)",
		}
		var keys []string
		for k := range deferred {
			keys = append(keys, k)
		}
		keys = sortedStrings(keys)
		var labels []string
		for _, k := range keys {
			if lab, ok := labelsMap[k]; ok {
				labels = append(labels, lab)
			} else {
				labels = append(labels, k)
			}
		}
		parts = append(parts, "deferred: "+strings.Join(labels, ", "))
	}
	if len(parts) == 0 {
		if be, ok := result["backend_error"].(string); ok && be != "" {
			return strings.Join(append(lines, "Gateway reloaded plugins."), "\n")
		}
		return strings.Join(append(lines, "Gateway reloaded plugins; nothing of this plugin needs a session or restart."), "\n")
	}
	return strings.Join(append(lines, "Gateway reloaded plugins — "+strings.Join(parts, "; ")+"."), "\n")
}

func asStringSlice(v any) []string {
	switch t := v.(type) {
	case []string:
		return t
	case []any:
		var out []string
		for _, item := range t {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func sortedStrings(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}
