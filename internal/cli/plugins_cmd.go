package cli

import (
	"fmt"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func init() {
	Register("plugins list", cmdPluginsList)
}

func cmdPluginsList(c *Ctx) int {
	homeDir := home.Dir()
	cfg, err := config.Load(home.ConfigPath())
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	enabled := plugins.NameSet(cfg, "plugins", "enabled")
	disabled := plugins.NameSet(cfg, "plugins", "disabled")
	active := plugins.ActiveNames(cfg)
	root := plugins.UserPluginsDir(homeDir)
	all := plugins.DiscoverUser(homeDir)
	opts := plugins.ListOpts{
		Enabled:   boolArg(c, "enabled"),
		User:      boolArg(c, "user"),
		NoBundled: boolArg(c, "no_bundled"),
		Plain:     boolArg(c, "plain"),
		JSON:      boolArg(c, "json"),
	}
	fmt.Fprint(c.Stdout, plugins.Format(all, opts, enabled, disabled, active, root))
	return 0
}
