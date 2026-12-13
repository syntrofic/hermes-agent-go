package slash

import (
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func cmdPlugins(args, _ string, env *Env) Result {
	parts := strings.Fields(args)
	home := env.HomeDisplay
	if home == "" {
		home = "$HERMES_HOME"
	}
	hours := env.PluginCheckHours
	rows := env.PluginRows
	bundled := env.BundledPluginCount
	lines, mutates := plugins.SlashPluginsRoute(parts, rows, bundled, home, env.PluginAutoApply, hours)
	if mutates {
		if env.SlashCommand != nil {
			return env.SlashCommand("plugins", args)
		}
		return textResult("Error: /plugins is not available in this execution context.")
	}
	if lines == nil {
		// unknown sub-verb under /plugins
		return textResult(strings.ReplaceAll(unimplementedFmt, "{name}", "plugins "+parts[0]))
	}
	return textResult(strings.Join(lines, "\n") + "\n")
}

// BindPluginRows fills Env.PluginRows from already-discovered entries.
// Callers supply entries (e.g. from a prior DiscoverAll in tests/CLI); this
// does not scan disk or talk to a plugin manager.
func (env *Env) BindPluginRows(
	entries []plugins.Entry,
	enabled, disabled, active map[string]struct{},
	pluginsRoot string,
	loaded map[string]plugins.LoadedPluginInfo,
) {
	if env == nil {
		return
	}
	user, bundled := plugins.SlashPluginRowsFromEntries(entries, enabled, disabled, active, pluginsRoot, loaded)
	env.PluginRows = user
	env.BundledPluginCount = bundled
}
