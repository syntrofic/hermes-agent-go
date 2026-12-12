package cli

import (
	"fmt"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func init() {
	Register("plugins check-updates", cmdPluginsCheckUpdates)
	Register("plugins check", cmdPluginsCheckUpdates) // alias
}

func cmdPluginsCheckUpdates(c *Ctx) int {
	h := home.Dir()
	results := plugins.RunChecks(h, plugins.RunChecksOpts{})
	if boolArg(c, "json") {
		fmt.Fprint(c.Stdout, plugins.FormatCheckUpdatesJSON(results))
		return 0
	}
	fmt.Fprint(c.Stdout, plugins.FormatCheckUpdatesTable(results))
	return 0
}
