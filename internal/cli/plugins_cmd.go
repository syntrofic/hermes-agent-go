package cli

import (
	"fmt"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func init() {
	Register("plugins list", cmdPluginsList)
	Register("plugins show", cmdPluginsShow)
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

func cmdPluginsShow(c *Ctx) int {
	name := strArg(c, "name")
	homeDir := home.Dir()
	cfg, err := config.Load(home.ConfigPath())
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	entry := plugins.FindUser(homeDir, name)
	if entry == nil {
		fmt.Fprint(c.Stdout, plugins.FormatShowNotFound(name))
		return 1
	}
	enabled := plugins.NameSet(cfg, "plugins", "enabled")
	disabled := plugins.NameSet(cfg, "plugins", "disabled")
	active := plugins.ActiveNames(cfg)
	root := plugins.UserPluginsDir(homeDir)
	status := plugins.Status(*entry, enabled, disabled, active, root)
	meta := plugins.ReadManifestMeta(entry.Dir)
	extra := plugins.ShowExtra{}
	if entry.Source != "bundled" && entry.Dir != "" {
		report := plugins.AuditPluginDir(entry.Dir)
		extra.RunsIn = plugins.FormatRunsIn(plugins.IsolationMode(cfg), report)
	}
	extra.SignIn = plugins.FormatSignInLine(meta.RequiresAuth)
	if entry.Dir != "" {
		n := plugins.CountSettingsFields(entry.Key, entry.Dir)
		extra.Settings = plugins.FormatSettingsLine(n, entry.Name)
	}
	fmt.Fprint(c.Stdout, plugins.FormatShow(*entry, meta, status, extra))
	return 0
}
