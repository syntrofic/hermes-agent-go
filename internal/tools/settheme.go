package tools

// set_theme — tools/set_theme_tool.py. Without a desktop renderer callback the
// official handler returns tool_error("set_theme is only available in the Hermes desktop app.").

const setThemeDesktopOnly = "set_theme is only available in the Hermes desktop app."

// SetThemeCallback is the desktop renderer bridge (official kw callback). Nil outside desktop.
var SetThemeCallback func(values map[string]any) map[string]any

// SetTheme is set_theme_tool.
func SetTheme(args map[string]any, _ Env) string {
	if SetThemeCallback == nil {
		return officialJSON(map[string]any{"error": setThemeDesktopOnly})
	}
	_ = args
	return officialJSON(map[string]any{"error": setThemeDesktopOnly})
}
