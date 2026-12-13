package tools

import (
	"strings"
)

var focusPanes = map[string]bool{
	"chat": true, "files": true, "terminal": true, "review": true, "sessions": true,
}

// DesktopUI is the optional desktop/TUI bridge for pane/terminal tools.
type DesktopUI interface {
	CloseTerminal(processID string) string
	ReadTerminal(startLine, count *int) string
	FocusPane(pane string) string
	ReadWindowBelow(startLine, count *int) string
	DesktopPreview(action string, args map[string]any) string
	DrivePreview(payload map[string]any) string
	AnnotatePreview(payload map[string]any) string
	GUITour(payload map[string]any) string
	ShowTip(payload map[string]any) error
	SetTheme(payload map[string]any) map[string]any
	ReactToMessage(payload map[string]any) error
	DesktopEnabled(setting string, fallback bool) bool
}

// CloseTerminal hides a desktop terminal tab without killing the process.
func CloseTerminal(args map[string]any, env Env) string {
	pid := strings.TrimSpace(argString(args, "process_id", ""))
	if pid == "" {
		return officialJSON(map[string]any{"error": "process_id is required (the background process whose tab to close)."})
	}
	if env.Desktop == nil {
		return officialJSON(map[string]any{"error": "close_terminal is only available in the Hermes desktop app."})
	}
	return env.Desktop.CloseTerminal(pid)
}

// ReadTerminal reads the in-app terminal pane via the desktop bridge.
func ReadTerminal(args map[string]any, env Env) string {
	if env.Desktop == nil {
		return officialJSON(map[string]any{"error": "read_terminal is only available in the Hermes desktop app."})
	}
	start, count, errMsg := optionalLineWindow(args)
	if errMsg != "" {
		return officialJSON(map[string]any{"error": errMsg})
	}
	return env.Desktop.ReadTerminal(start, count)
}

// FocusPane reveals a desktop pane.
func FocusPane(args map[string]any, env Env) string {
	pane := strings.TrimSpace(strings.ToLower(argString(args, "pane", "")))
	if !focusPanes[pane] {
		return officialJSON(map[string]any{"error": "pane must be one of: chat, files, terminal, review, sessions."})
	}
	if env.Desktop == nil {
		return officialJSON(map[string]any{"error": "Pane focus is only available in the Hermes desktop app."})
	}
	return env.Desktop.FocusPane(pane)
}

// ReadWindowBelow reads the window-below pane via the desktop bridge.
func ReadWindowBelow(args map[string]any, env Env) string {
	if env.Desktop == nil {
		return officialJSON(map[string]any{"error": "read_window_below is only available in the Hermes desktop app."})
	}
	start, count, errMsg := optionalLineWindow(args)
	if errMsg != "" {
		return officialJSON(map[string]any{"error": errMsg})
	}
	return env.Desktop.ReadWindowBelow(start, count)
}

func optionalLineWindow(args map[string]any) (start, count *int, errMsg string) {
	if _, has := args["start_line"]; has && args["start_line"] != nil {
		n, ok := asIntAny(args["start_line"])
		if !ok {
			return nil, nil, "start_line and count must be integers."
		}
		if n < 0 {
			n = 0
		}
		start = &n
	}
	if _, has := args["count"]; has && args["count"] != nil {
		n, ok := asIntAny(args["count"])
		if !ok {
			return nil, nil, "start_line and count must be integers."
		}
		if n < 1 {
			n = 1
		}
		count = &n
	}
	return start, count, ""
}

func asIntAny(v any) (int, bool) {
	return PythonInt(v)
}
