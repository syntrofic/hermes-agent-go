package plugins

import (
	"fmt"
)

// ResolvePluginKey is official _resolve_plugin_key over fixture inputs.
// Prefer ManifestKey(key,name) when key or name is set; else the raw string id.
func ResolvePluginKey(raw string, key, name string) string {
	if key != "" || name != "" {
		return ManifestKey(key, name)
	}
	return raw
}

// ResolvePluginKeyFromLoaded is _resolve_plugin_key for a LoadedPlugin-shaped fixture.
func ResolvePluginKeyFromLoaded(key, name string) string {
	return ManifestKey(key, name)
}

// LedgerToolNames is the set of registration keys with kind=="tool".
func LedgerToolNames(registrations []*PluginRegistration) map[string]struct{} {
	out := map[string]struct{}{}
	for _, r := range registrations {
		if r != nil && r.Kind == "tool" {
			out[r.Key] = struct{}{}
		}
	}
	return out
}

// PreledgerToolNames is official preledger_tools selection: names in the
// manager-local tool set that are NOT ledger-owned (would be deregistered on
// unload-all). Does not call tools.registry.
func PreledgerToolNames(pluginToolNames []string, ledgerTools map[string]struct{}) []string {
	var out []string
	for _, n := range pluginToolNames {
		if _, owned := ledgerTools[n]; owned {
			continue
		}
		out = append(out, n)
	}
	return out
}

// UnloadToolsRegistryUnavailableDebug is the defensive debug typography when
// tools.registry cannot be imported during unload-all sweep.
func UnloadToolsRegistryUnavailableDebug(errText string) string {
	return fmt.Sprintf("unload: tools.registry unavailable: %s", errText)
}

// UnloadToolDeregisterFailedDebug is the defensive debug typography when a
// preledger tool deregister fails.
func UnloadToolDeregisterFailedDebug(toolName, errText string) string {
	return fmt.Sprintf("unload: tool deregister %s failed: %s", toolName, errText)
}

// SelectPersistentCarryover extends carryover with active persistent handles
// not already present (by pointer identity). Used by _reset_after_unload_all
// before clearing ledgers. Fixture-only; does not clear containers.
func SelectPersistentCarryover(carryover, activePersistent []*PluginRegistration) []*PluginRegistration {
	seen := map[*PluginRegistration]struct{}{}
	out := make([]*PluginRegistration, 0, len(carryover)+len(activePersistent))
	for _, r := range carryover {
		if r == nil {
			continue
		}
		seen[r] = struct{}{}
		out = append(out, r)
	}
	for _, r := range activePersistent {
		if r == nil {
			continue
		}
		if _, ok := seen[r]; ok {
			continue
		}
		out = append(out, r)
	}
	return out
}

// WouldClearAfterUnloadAll lists the manager-local container names cleared by
// _reset_after_unload_all (documentation/selection only — does not clear).
func WouldClearAfterUnloadAll() []string {
	return []string{
		"_ownership_ledger", "_plugins", "_hooks", "_middleware",
		"_plugin_tool_names", "_plugin_platform_names", "_cli_commands",
		"_plugin_commands", "_plugin_skills", "_automation_blueprints", "_portable_mcp_servers",
		"_portable_mcp_server_plugins", "_aux_tasks", "_system_prompt_sections", "_approval_transports",
		"_slack_action_handlers", "_predeclared_modules", "_predeclared_tools",
		"_platform_handler_factories",
	}
}
