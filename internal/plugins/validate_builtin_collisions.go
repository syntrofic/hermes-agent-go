package plugins

import (
	"fmt"
	"sort"
	"strings"
)

// Embedded v0.23.6 tools.toolsets.BUILTIN_TOOL_NAMES (union of TOOLSETS tools).
// Used for static built-in collision checks without importing tool modules.
var builtinToolNames = map[string]bool{
	"annotate_preview": true, "browser_cdp": true, "browser_dialog": true, "browser_exec": true,
	"browser_vault": true, "clarify": true, "close_terminal": true, "computer_use": true,
	"cronjob_manage": true, "delegate_task": true, "desktop_preview": true, "desktop_project": true,
	"discord": true, "discord_admin": true, "drive_preview": true, "execute_code": true,
	"focus_pane": true, "gui_tour": true, "image_generate": true, "kanban_attach": true,
	"kanban_attach_url": true, "kanban_attachments": true, "kanban_block": true, "kanban_comment": true,
	"kanban_complete": true, "kanban_create": true, "kanban_heartbeat": true, "kanban_link": true,
	"kanban_list": true, "kanban_request_changes": true, "kanban_request_review": true, "kanban_show": true,
	"kanban_unblock": true, "manage_catalog": true, "manage_connections": true, "memory": true,
	"patch": true, "process_manage": true, "react_to_message": true, "read_file": true,
	"read_terminal": true, "read_window_below": true, "search_files": true, "session_search": true,
	"set_theme": true, "setup_beat": true, "show_tip": true, "skill_manage": true,
	"skill_view": true, "skills_list": true, "terminal": true, "text_to_speech": true,
	"todo_list": true, "video_analyze": true, "video_generate": true, "vision_analyze": true,
	"web_extract": true, "web_search": true, "write_file": true, "x_search": true,
	"xai_video_edit": true, "xai_video_extend": true,
}

// Embedded official core_ships_platform names: Platform enum values ∪ bundled
// plugins/platforms scan (gateway.platform_registry / Platform._scan_bundled_plugin_platforms).
var coreShipsPlatforms = map[string]bool{
	"a2a": true, "api_server": true, "bluebubbles": true, "buzz": true, "discord": true,
	"email": true, "google_chat": true, "irc": true, "line": true, "local": true,
	"matrix": true, "mattermost": true, "msgraph_webhook": true, "ntfy": true, "photon": true,
	"raft": true, "relay": true, "signal": true, "simplex": true, "slack": true,
	"sms": true, "teams": true, "telegram": true, "webhook": true, "whatsapp": true,
	"whatsapp_cloud": true,
}

// platformBundleExtras is hermes-<platform> toolset tools minus _HERMES_CORE_TOOLS
// (only discord carries extras on v0.23.6).
var platformBundleExtras = map[string]map[string]bool{
	"discord": {"discord": true, "discord_admin": true},
}

func declaredToolNames(manifest map[string]any) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range stringList(manifest["provides_tools"]) {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

func bundledPlatformTools(manifest map[string]any) map[string]bool {
	name := strings.ToLower(strings.TrimSpace(asString(manifest["name"])))
	if asString(manifest["kind"]) != "platform" || name == "" || !coreShipsPlatforms[name] {
		return nil
	}
	return platformBundleExtras[name]
}

// checkBuiltinCollisions is official _check_builtin_collisions for the declared-only
// path (recorded registrations empty — no capability probe). Platform handover
// exemptions use embedded hermes-<platform> extras.
func checkBuiltinCollisions(report *ValidationReport, manifest map[string]any) {
	candidates := map[string]bool{}
	for _, t := range declaredToolNames(manifest) {
		candidates[t] = true
	}
	if len(candidates) == 0 {
		report.add("built-in tool collisions", true, "no tools to check")
		return
	}
	handed := map[string]bool{}
	for t := range candidates {
		if builtinToolNames[t] && bundledPlatformTools(manifest)[t] {
			handed[t] = true
		}
	}
	var collisions []string
	for t := range candidates {
		if builtinToolNames[t] && !handed[t] {
			collisions = append(collisions, t)
		}
	}
	sort.Strings(collisions)
	if len(collisions) > 0 {
		report.add("built-in tool collisions", false,
			"tool name(s) collide with built-in tools: "+strings.Join(collisions, ", "))
		return
	}
	if len(handed) > 0 {
		var names []string
		for t := range handed {
			names = append(names, t)
		}
		sort.Strings(names)
		report.add("built-in tool collisions", true,
			fmt.Sprintf("declares %s of the bundled platform it takes over", strings.Join(names, ", ")))
		return
	}
	report.add("built-in tool collisions", true, "no collisions")
}
