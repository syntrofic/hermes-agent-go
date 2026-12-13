package tools

import (
	"fmt"
	"regexp"
	"strings"
)

// set_theme — tools/set_theme_tool.py.

const setThemeDesktopOnly = "set_theme is only available in the Hermes desktop app."

// SetTheme is set_theme_tool.
func SetTheme(args map[string]any, env Env) string {
	if env.Desktop == nil {
		return officialJSON(map[string]any{"error": setThemeDesktopOnly})
	}
	values := map[string]any{}
	for _, key := range []string{"accent", "mode", "layout"} {
		if value := strings.TrimSpace(argString(args, key, "")); value != "" {
			values[key] = value
		}
	}
	if args["picker"] != nil {
		picker := argString(args, "picker", "")
		if !oneOf(picker, []string{"accent", "layout"}) {
			return toolErrorJSON("picker must be one of: accent, layout.")
		}
		if len(values) > 0 {
			return toolErrorJSON("picker shows a card for the user to choose; pass picker alone, without values.")
		}
		return officialJSON(env.Desktop.SetTheme(map[string]any{"picker": picker}))
	}
	if len(values) == 0 {
		return toolErrorJSON("Pass at least one of accent, mode or layout, or picker to let the user choose.")
	}
	if mode, ok := values["mode"]; ok && !oneOf(mode.(string), []string{"light", "dark", "system"}) {
		return officialJSON(map[string]any{"success": false, "error": fmt.Sprintf("Unknown mode %q.", mode), "available": []string{"light", "dark", "system"}})
	}
	if accent, ok := values["accent"]; ok {
		value := accent.(string)
		if !oneOf(value, []string{"mono", "green", "cyan", "nous", "violet", "pink", "red", "orange", "theme"}) &&
			!regexp.MustCompile(`^#[0-9a-fA-F]{6}$`).MatchString(value) {
			return officialJSON(map[string]any{"success": false, "error": fmt.Sprintf("Unknown accent %q: use a swatch id, 'theme' or #rrggbb.", value),
				"available": []string{"mono", "green", "cyan", "nous", "violet", "pink", "red", "orange", "theme"}})
		}
	}
	return officialJSON(env.Desktop.SetTheme(values))
}
