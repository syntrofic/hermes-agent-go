package plugins

import (
	"fmt"
	"sort"
)

// Official relay_plugin_cutover constants (key names only; no env values).
const RelayPluginsConfigEnv = "HERMES_NEMO_RELAY_PLUGINS_TOML"

// LegacyRelayPluginKeys is official LEGACY_RELAY_PLUGIN_KEYS.
var LegacyRelayPluginKeys = map[string]struct{}{
	"nemo_relay":               {},
	"observability/nemo_relay": {},
}

// IsLegacyRelayPluginKey reports whether plugin is a removed Relay plugin identity.
func IsLegacyRelayPluginKey(plugin string) bool {
	_, ok := LegacyRelayPluginKeys[plugin]
	return ok
}

// LegacyRelayPluginKeysFromValues is official legacy_relay_plugin_keys over a fixture list.
func LegacyRelayPluginKeysFromValues(values []string) []string {
	seen := map[string]struct{}{}
	for _, v := range values {
		if IsLegacyRelayPluginKey(v) {
			seen[v] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// LegacyRelayExportEnvVarNames is the official LEGACY_RELAY_EXPORT_ENV_VARS set (names only).
func LegacyRelayExportEnvVarNames() []string {
	names := []string{
		"HERMES_NEMO_RELAY_ATOF_ENABLED",
		"HERMES_NEMO_RELAY_ATOF_OUTPUT_DIRECTORY",
		"HERMES_NEMO_RELAY_ATOF_FILENAME",
		"HERMES_NEMO_RELAY_ATOF_MODE",
		"HERMES_NEMO_RELAY_ATIF_ENABLED",
		"HERMES_NEMO_RELAY_ATIF_OUTPUT_DIRECTORY",
		"HERMES_NEMO_RELAY_ATIF_FILENAME_TEMPLATE",
		"HERMES_NEMO_RELAY_ATIF_AGENT_NAME",
		"HERMES_NEMO_RELAY_ATIF_AGENT_VERSION",
		"HERMES_NEMO_RELAY_ATIF_EXPORT_TIMEOUT_S",
		"HERMES_NEMO_RELAY_ATIF_MODEL_NAME",
		"HERMES_NEMO_RELAY_ATIF_SUBAGENT_EXPORT_MODE",
	}
	sort.Strings(names)
	return names
}

// ConfiguredLegacyRelayEnvVarNames is official configured_legacy_relay_env_vars over a fixture
// presence map. Returns sorted key names only — never echoes env values.
// present[name]==true means the fixture treats that key as non-empty.
func ConfiguredLegacyRelayEnvVarNames(present map[string]bool) []string {
	var out []string
	for _, name := range LegacyRelayExportEnvVarNames() {
		if present[name] {
			out = append(out, name)
		}
	}
	return out
}

// LegacyRelayRemovedRefuse is cmd_enable's _refuse_legacy_relay typography (plain).
func LegacyRelayRemovedRefuse(plugin string) string {
	return fmt.Sprintf(
		"Plugin '%s' was removed. Relay lifecycle is owned by Hermes core; "+
			"configure a standard user or system Relay plugins.toml, or use %s for an explicit user-file override.",
		plugin, RelayPluginsConfigEnv)
}

// PluginEnabledLine is cmd_enable's success typography (plain; no enable write).
func PluginEnabledLine(key string) string {
	return fmt.Sprintf("✓ Plugin %s enabled.", key)
}

// PluginAlreadyEnabledLine is cmd_enable's no-op typography.
func PluginAlreadyEnabledLine(key string) string {
	return fmt.Sprintf("Plugin '%s' is already enabled.", key)
}

// PluginDisabledLine is cmd_disable's success typography (plain; no disable write).
func PluginDisabledLine(key string) string {
	return fmt.Sprintf("⊘ Plugin %s disabled.", key)
}

// PluginAlreadyDisabledLine is cmd_disable's no-op typography.
func PluginAlreadyDisabledLine(key string) string {
	return fmt.Sprintf("Plugin '%s' is already disabled.", key)
}

// PlanEnableConsoleOutcome mirrors cmd_enable's console branch over fixtures.
// Does not enable, consent, or write. Returns (changed, line).
func PlanEnableConsoleOutcome(key string, alreadyEnabled bool) (changed bool, line string) {
	if alreadyEnabled {
		return false, PluginAlreadyEnabledLine(key)
	}
	return true, PluginEnabledLine(key)
}

// PlanDisableConsoleOutcome mirrors cmd_disable's console branch over fixtures.
// Does not disable or write. Returns (changed, line). When unchanged, only the
// already-disabled line (no gateway hint). When changed, caller may append GatewayReloadHint.
func PlanDisableConsoleOutcome(key string, alreadyDisabled bool) (changed bool, line string) {
	if alreadyDisabled {
		return false, PluginAlreadyDisabledLine(key)
	}
	return true, PluginDisabledLine(key)
}

// PluginRemovedCLILine is cmd_remove's success typography (plain).
// pluginsDirDisplay must be a TESTONLY path fixture — never echo real paths.
func PluginRemovedCLILine(name, pluginsDirDisplay string) string {
	return fmt.Sprintf("✗ Plugin %s removed from %s", name, pluginsDirDisplay)
}

// MemoryProviderResetHint is cmd_remove's memory.provider reset notice (plain).
func MemoryProviderResetHint() string {
	return "memory.provider pointed at this plugin and was reset; run `hermes memory setup` to pick another."
}

// CouldNotRemovePluginError is cmd_remove / dashboard_remove failure typography.
// excText must be a TESTONLY fixture — never echo real OS errors with paths.
func CouldNotRemovePluginError(name, excText string) string {
	return fmt.Sprintf("Could not remove plugin '%s': %s", name, excText)
}

// DashboardRemoveBundledRefuse is dashboard_remove_user_plugin's bundled refuse.
func DashboardRemoveBundledRefuse() string {
	return "Bundled plugins cannot be removed from the dashboard."
}

// DashboardRemoveNotFoundResult is dashboard_remove_user_plugin's missing-dir refuse.
// pluginsDirDisplay must be a TESTONLY path fixture.
func DashboardRemoveNotFoundResult(name, pluginsDirDisplay string) map[string]any {
	return map[string]any{
		"ok":    false,
		"error": fmt.Sprintf("Plugin '%s' was not found under %s.", name, pluginsDirDisplay),
	}
}

// DashboardRemoveErrorResult is dashboard_remove_user_plugin's exception envelope.
func DashboardRemoveErrorResult(name, excText string) map[string]any {
	return map[string]any{
		"ok":    false,
		"error": CouldNotRemovePluginError(name, excText),
	}
}

// DashboardRemoveOKResult is dashboard_remove_user_plugin's success envelope over fixtures.
// Does not delete trees or forget grants. clearedMemoryProvider stands in for forget_config.
func DashboardRemoveOKResult(name string, clearedMemoryProvider bool) map[string]any {
	out := map[string]any{
		"ok":   true,
		"name": name,
	}
	if clearedMemoryProvider {
		out["cleared_memory_provider"] = true
	}
	return out
}

// PlanRemoveCLILines mirrors cmd_remove's success console lines over fixtures (no delete).
func PlanRemoveCLILines(name, pluginsDirDisplay string, clearedMemoryProvider bool) []string {
	lines := []string{PluginRemovedCLILine(name, pluginsDirDisplay)}
	if clearedMemoryProvider {
		lines = append(lines, MemoryProviderResetHint())
	}
	return lines
}
