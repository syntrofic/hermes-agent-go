package toolsets

// Local tool availability follows the execution registry. Schemas for tools
// that only exist upstream must not be advertised by the Go agent.
var localTools = map[string]bool{
	"annotate_preview":       true,
	"browser_cdp":            true,
	"browser_dialog":         true,
	"browser_exec":           true,
	"browser_vault":          true,
	"clarify":                true,
	"computer_use":           true,
	"close_terminal":         true,
	"cronjob_manage":         true,
	"delegate_task":          true,
	"desktop_preview":        true,
	"desktop_project":        true,
	"discord":                true,
	"discord_admin":          true,
	"drive_preview":          true,
	"execute_code":           true,
	"focus_pane":             true,
	"image_generate":         true,
	"kanban_attach":          true,
	"kanban_attach_url":      true,
	"kanban_attachments":     true,
	"kanban_block":           true,
	"kanban_comment":         true,
	"kanban_complete":        true,
	"kanban_create":          true,
	"kanban_heartbeat":       true,
	"kanban_link":            true,
	"kanban_list":            true,
	"kanban_request_changes": true,
	"kanban_request_review":  true,
	"kanban_schedule":        true,
	"kanban_show":            true,
	"kanban_unblock":         true,
	"memory":                 true,
	"patch":                  true,
	"process_manage":         true,
	"react_to_message":       true,
	"read_file":              true,
	"read_terminal":          true,
	"read_window_below":      true,
	"search_files":           true,
	"session_search":         true,
	"set_theme":              true,
	"show_tip":               true,
	"skill_manage":           true,
	"skill_view":             true,
	"skills_list":            true,
	"terminal":               true,
	"text_to_speech":         true,
	"todo_list":              true,
	"video_analyze":          true,
	"video_generate":         true,
	"vision_analyze":         true,
	"web_extract":            true,
	"web_search":             true,
	"write_file":             true,
}

func (v *View) localToolAvailable(name string) bool {
	if localTools[name] {
		return true
	}
	if nameInSet(Data.PluginKeys, name) {
		return true
	}
	return false
}
