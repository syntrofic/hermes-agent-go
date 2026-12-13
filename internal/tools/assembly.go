package tools

import (
	"strings"
)

var defaultDeferredTools = map[string]bool{
	"computer_use": true, "session_search": true, "image_generate": true, "todo_list": true,
	"process_manage": true, "cronjob_manage": true, "browser_vault": true, "text_to_speech": true,
	"manage_connections": true, "drive_preview": true, "gui_tour": true, "desktop_preview": true,
	"annotate_preview": true, "manage_catalog": true, "show_tip": true, "desktop_project": true,
	"kanban_list": true, "kanban_unblock": true,
	"close_terminal": true, "set_theme": true, "read_terminal": true, "read_window_below": true,
	"focus_pane":  true,
	"browser_cdp": true, "browser_dialog": true,
}

// Assembly carries the model-visible list separately from the complete session
// scope. Deferred tools remain callable through the bridge but leave tools[].
type Assembly struct {
	Names     []string
	Deferred  []string
	Visible   []string
	Activated bool
}

// DeferralEnabled mirrors the upstream tri-state config. Auto currently
// activates whenever at least one eligible tool exists.
func DeferralEnabled(cfg any) bool {
	value, ok := configValue(cfg, "tools", "tool_search", "enabled")
	if !ok || value == nil {
		return true
	}
	switch v := value.(type) {
	case bool:
		return v
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "off", "false", "0", "no":
			return false
		}
	}
	return true
}

// AssembleToolNames applies progressive disclosure to one selected local list.
// The pre-assembly list is the scope used by tool_search, tool_describe and
// tool_call, so disabled tools never enter the bridge catalog.
func AssembleToolNames(names []string, cfg any) Assembly {
	result := Assembly{Names: append([]string{}, names...), Deferred: []string{}, Visible: append([]string{}, names...)}
	incoming := make([]string, 0, len(names))
	for _, name := range names {
		incoming = append(incoming, name)
	}
	result.Names = append([]string{}, incoming...)
	result.Visible = append([]string{}, incoming...)
	if !DeferralEnabled(cfg) {
		return result
	}
	deferNames := effectiveDeferNames(cfg)
	visible, deferred := []string{}, []string{}
	for _, name := range incoming {
		if toolCallBridges[name] {
			continue
		}
		if isDeferrableToolName(name, deferNames) {
			deferred = append(deferred, name)
		} else {
			visible = append(visible, name)
		}
	}
	result.Visible, result.Deferred = visible, deferred
	if len(deferred) == 0 {
		return result
	}
	result.Activated = true
	result.Names = append([]string{}, visible...)
	result.Names = append(result.Names, "tool_search", "tool_describe", "tool_call")
	return result
}

func isDeferrableToolName(name string, deferNames map[string]bool) bool {
	if toolCallBridges[name] {
		return false
	}
	if deferNames[name] {
		return true
	}
	if hermesCoreTools[name] {
		return false
	}
	switch toolsetForDeferredTool(name) {
	case "desktop_ui", "project", "catalog", "onboarding":
		return false
	}
	return true
}

func effectiveDeferNames(cfg any) map[string]bool {
	if value, ok := configValue(cfg, "tools", "tool_search", "defer"); ok {
		if list, ok := stringSlice(value); ok {
			out := map[string]bool{}
			for _, name := range list {
				out[name] = true
			}
			return out
		}
	}
	out := map[string]bool{}
	for name := range defaultDeferredTools {
		out[name] = true
	}
	return out
}
