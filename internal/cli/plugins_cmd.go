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
	Register("plugins search", cmdPluginsSearch)
	Register("plugins browse", cmdPluginsBrowse)
	Register("plugins validate", cmdPluginsValidate)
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
	all := plugins.DiscoverAll(homeDir)
	meta := plugins.ReadInstallMetadata(homeDir)
	opts := plugins.ListOpts{
		Enabled:   boolArg(c, "enabled"),
		User:      boolArg(c, "user"),
		NoBundled: boolArg(c, "no_bundled"),
		Plain:     boolArg(c, "plain"),
		JSON:      boolArg(c, "json"),
	}
	fmt.Fprint(c.Stdout, plugins.Format(all, opts, enabled, disabled, active, root, meta))
	return 0
}

func cmdPluginsShow(c *Ctx) int {
	// Official argparse aliases info→show (plugins_action becomes "show").
	// Official also defines cmd_info (catalog-first); the "info" dispatch key is
	// unreachable via argparse, so when the user typed "info" we honor that
	// catalog-first path without changing bare `plugins show` typography.
	if argvUsedPluginsInfo(c) {
		return cmdPluginsInfo(c)
	}
	return cmdPluginsShowInstalled(c)
}

func cmdPluginsInfo(c *Ctx) int {
	name := strArg(c, "name")
	if e := plugins.FindCatalogEntry(name); e != nil {
		fmt.Fprint(c.Stdout, plugins.FormatCatalogInfo(*e))
		return 0
	}
	return cmdPluginsShowInstalled(c)
}

func cmdPluginsShowInstalled(c *Ctx) int {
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
	meta := plugins.ManifestMeta{}
	extra := plugins.ShowExtra{}
	if plugins.IsPluginDir(entry.Dir) {
		meta = plugins.ReadManifestMeta(entry.Dir)
		if entry.Source != "bundled" {
			report := plugins.AuditPluginDir(entry.Dir)
			extra.RunsIn = plugins.FormatRunsIn(plugins.IsolationMode(cfg), report)
		}
		n := plugins.CountSettingsFields(entry.Key, entry.Dir)
		extra.Settings = plugins.FormatSettingsLine(n, entry.Name)
	}
	extra.SignIn = plugins.FormatSignInLine(meta.RequiresAuth)
	fmt.Fprint(c.Stdout, plugins.FormatShow(*entry, meta, status, extra))
	return 0
}

func argvUsedPluginsInfo(c *Ctx) bool {
	for _, a := range c.Argv {
		if a == "info" {
			return true
		}
	}
	return false
}

func cmdPluginsSearch(c *Ctx) int {
	term := strArg(c, "term")
	jsonOut := boolArg(c, "json")
	fmt.Fprint(c.Stdout, plugins.FormatSearch(term, jsonOut))
	return 0
}

func cmdPluginsBrowse(c *Ctx) int {
	// Official browse = cmd_search("").
	fmt.Fprint(c.Stdout, plugins.FormatSearch("", boolArg(c, "json")))
	return 0
}

func cmdPluginsValidate(c *Ctx) int {
	if boolArg(c, "install_deps") {
		return notImplemented(c, "plugins validate --install-deps")
	}
	path := strArg(c, "path")
	report := plugins.ValidatePluginDir(path)
	if boolArg(c, "json") {
		fmt.Fprint(c.Stdout, plugins.FormatValidateJSON(report))
	} else {
		fmt.Fprint(c.Stdout, plugins.FormatValidate(report))
	}
	return report.ExitCode()
}
