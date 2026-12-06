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
		sub := "plugins"
		if len(parts) > 0 {
			sub = "plugins " + parts[0]
		}
		return textResult(strings.ReplaceAll(unimplementedFmt, "{name}", sub))
	}
	if lines == nil {
		// unknown sub-verb under /plugins
		return textResult(strings.ReplaceAll(unimplementedFmt, "{name}", "plugins "+parts[0]))
	}
	return textResult(strings.Join(lines, "\n") + "\n")
}
