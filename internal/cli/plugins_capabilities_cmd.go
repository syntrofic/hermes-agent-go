package cli

import (
	"fmt"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func init() {
	Register("plugins capabilities", cmdPluginsCapabilities)
}

func cmdPluginsCapabilities(c *Ctx) int {
	name := strArg(c, "name")
	h := home.Dir()
	rows, found := plugins.ListCapabilityRows(h, name)
	if name != "" && !found {
		return pluginsFail(c, "[red]No plugin named '"+name+"'.[/red] Run `hermes plugins list` to see the exact names "+
			"(nested plugins use their full key, e.g. web/firecrawl). Bundled plugins can "+
			"only be enabled or disabled. To add one: `hermes plugins install <owner/repo>`.")
	}
	fmt.Fprint(c.Stdout, plugins.FormatCapabilities(rows))
	return 0
}
