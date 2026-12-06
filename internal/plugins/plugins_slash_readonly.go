package plugins

import "strings"

// PluginsSlashReadonly routes official plugins_slash_action read-only branches.
// update with args → usage; auto-update bad arg → usage; auto-update with
// injected state → status line. Does NOT apply updates or write config.
// Returns nil when the action would mutate (bare update / on|off write).
func PluginsSlashReadonly(parts []string, autoApply bool, checkHours float64) []string {
	if len(parts) == 0 {
		return nil
	}
	switch parts[0] {
	case "update":
		if len(parts) > 1 {
			return []string{PluginsSlashUpdateUsage()}
		}
		// bare update applies — leftover (caller keeps exit 70 / unimplemented)
		return nil
	case "auto-update", "autoupdate":
		arg := ""
		if len(parts) > 1 {
			arg = strings.ToLower(parts[1])
		}
		if arg != "" && arg != "on" && arg != "off" {
			return []string{PluginsSlashAutoUpdateUsage()}
		}
		if arg == "on" || arg == "off" {
			// would write config — leftover
			return nil
		}
		// arg == "" → read state only
		return []string{PluginsSlashAutoUpdateStateLine(autoApply, checkHours)}
	default:
		return nil
	}
}

// PluginsSlashIdleTasksHint is a read-only pointer to the CLI (slash has no idle-tasks verb).
func PluginsSlashIdleTasksHint() string {
	return "List or pause idle tasks with `hermes plugins idle-tasks` in a terminal"
}

// PluginsSlashDispatch is the slash-facing wrapper: prefixes official
// "Plugin updates:" only when a mutating bare update would run (returns nil
// body for leftover). Read-only branches return their lines as-is.
func PluginsSlashDispatch(parts []string, autoApply bool, checkHours float64) (lines []string, mutates bool) {
	if len(parts) == 0 {
		return nil, false
	}
	if parts[0] == "update" && len(parts) == 1 {
		return nil, true // would call update_all_unattended
	}
	if (parts[0] == "auto-update" || parts[0] == "autoupdate") && len(parts) > 1 {
		arg := parts[1]
		if arg == "on" || arg == "off" || arg == "ON" || arg == "OFF" {
			return nil, true
		}
	}
	out := PluginsSlashReadonly(parts, autoApply, checkHours)
	return out, false
}
