package plugins

import (
	"fmt"
	"strconv"
	"strings"
)

// PluginsUpdateYesWithNameError is official --yes with a named update.
func PluginsUpdateYesWithNameError() string {
	return "Error: --yes only applies to `hermes plugins update` with no name."
}

// PluginsUpdateForceWithoutNameError is official --force on update-all.
func PluginsUpdateForceWithoutNameError() string {
	return "Error: --force applies to one named plugin: `hermes plugins update <name> --force`."
}

// UnknownPluginsActionError is official plugins_command unknown action typography
// (Rich tags stripped for non-TTY).
func UnknownPluginsActionError(action string) string {
	return fmt.Sprintf("Unknown plugins action: %s", action)
}

// PluginsAutoUpdateCadence is the parenthetical cadence half of CLI auto-update status.
func PluginsAutoUpdateCadence(checkHours float64) string {
	if checkHours > 0 {
		return fmt.Sprintf("checked every %sh by the gateway",
			strconv.FormatFloat(checkHours, 'g', -1, 64))
	}
	return "the gateway's check is off: plugins.auto_update_check_hours is 0"
}

// PluginsAutoUpdateCLILine is official auto-update print (non-TTY, on/off plain).
func PluginsAutoUpdateCLILine(autoApply bool, checkHours float64) string {
	word := "off"
	if autoApply {
		word = "on"
	}
	return fmt.Sprintf("Plugin auto-update: %s (%s; updates load in new sessions)",
		word, PluginsAutoUpdateCadence(checkHours))
}

// PluginsSlashAutoUpdateAliases recognizes official autoupdate alias.
func PluginsSlashAutoUpdateAliases(verb string) bool {
	v := strings.ToLower(strings.TrimSpace(verb))
	return v == "auto-update" || v == "autoupdate"
}
