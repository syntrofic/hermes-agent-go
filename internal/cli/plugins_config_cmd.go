package cli

import (
	"fmt"
	"os"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func init() {
	Register("plugins config", cmdPluginsConfig)
	Register("plugins configure", cmdPluginsConfig)
	Register("plugins settings", cmdPluginsConfig)
	Register("plugins trust-update-url", cmdPluginsTrustUpdateURL)
}

// cmdPluginsConfig is official plugins_settings.cli.cmd_config.
// Non-TTY: print_fields. TTY: curses editor is not ported (exit 70), matching the
// bare-plugins interactive gap; scripts and pipes get the real listing.
func cmdPluginsConfig(c *Ctx) int {
	name := strArg(c, "name")
	h := home.Dir()
	entry := plugins.FindUser(h, name)
	if entry == nil {
		return pluginsFail(c, fmt.Sprintf("[red]Plugin '%s' not found.[/red]\n[dim]List installed plugins:[/dim] hermes plugins list", name))
	}
	pname, key, dir := entry.Name, entry.Key, entry.Dir
	fields := plugins.CollectConfigFields(h, key, dir)
	if len(fields) == 0 {
		fmt.Fprint(c.Stdout, plugins.FormatConfigNoSettings(pname))
		return 0
	}
	in, okIn := c.Stdin.(*os.File)
	out, okOut := c.Stdout.(*os.File)
	tty := okIn && okOut && isTTY(in) && isTTY(out)
	if !tty {
		fmt.Fprint(c.Stdout, plugins.FormatConfigFields(pname, key, fields))
		return 0
	}
	return notImplemented(c, "plugins config")
}

// cmdPluginsTrustUpdateURL is official cmd_trust_update_url.
func cmdPluginsTrustUpdateURL(c *Ctx) int {
	name := strArg(c, "name")
	h := home.Dir()
	dir, err := plugins.RequireInstalledPlugin(h, name)
	if err != nil {
		// Prefer the official rich unknown-plugin message when the name does not resolve.
		if entry := plugins.FindUser(h, name); entry == nil {
			if _, serr := plugins.SanitizePluginName(name, plugins.UserPluginsDir(h), true); serr == nil {
				return pluginsFail(c, plugins.UnknownPluginMessage(name, true, plugins.LeftCoreMovedInstallHint(name)))
			}
		}
		msg := err.Error()
		if strings.HasPrefix(msg, "Error:") {
			return pluginsFail(c, "[red]Error:[/red]"+msg[len("Error:"):])
		}
		return pluginsFail(c, "[red]Error:[/red] "+msg)
	}
	message, ferr := plugins.TrustUpdateURL(h, name, dir)
	if strings.HasPrefix(message, "Nothing to trust:") {
		richOut(c.Stdout, "[yellow]Nothing to trust:[/yellow]"+strings.TrimPrefix(message, "Nothing to trust:"))
		if ferr != nil {
			return 1
		}
		return 0
	}
	if ferr != nil {
		if strings.HasPrefix(message, "Error:") {
			richOut(c.Stdout, "[red]Error:[/red]"+message[len("Error:"):])
		} else {
			richOut(c.Stdout, "[red]Error:[/red] "+message)
		}
		return 1
	}
	// Success: "✓ Trusted NAME update_url:\n  old: ...\n  new: ..."
	lines := strings.SplitN(message, "\n", 2)
	head := lines[0]
	rest := ""
	if len(lines) > 1 {
		rest = "\n" + lines[1]
	}
	namePart := strings.TrimSuffix(strings.TrimPrefix(head, "✓ Trusted "), " update_url:")
	richOut(c.Stdout, fmt.Sprintf("[green]✓[/green] Trusted [bold]%s[/bold] update_url:%s", namePart, rest))
	return 0
}
