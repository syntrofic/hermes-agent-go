package cli

import (
	"fmt"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func init() {
	Register("plugins pack", cmdPluginsPack)
	Register("plugins pack show", cmdPluginsPackShow)
	Register("plugins pack export", cmdPluginsPackExport)
	Register("plugins pack install", cmdPluginsPackInstall)
}

func cmdPluginsPack(c *Ctx) int {
	return pluginsFail(c, "[red]Error:[/red] Usage: hermes plugins pack {install|export|show}")
}

func cmdPluginsPackShow(c *Ctx) int {
	src := strArg(c, "source")
	pack, err := plugins.LoadPack(src)
	if err != nil {
		return pluginsFail(c, "[red]Error:[/red] "+err.Error())
	}
	resolved := plugins.ResolvePackPlugins(pack, nil)
	plugins.WritePackReview(c.Stdout, pack, resolved)
	unresolved := 0
	for _, rp := range resolved {
		if rp.Identifier == "" {
			unresolved++
		}
	}
	if unresolved > 0 {
		richOut(c.Stdout, "\n[yellow]"+plugins.PackShowUnresolvedWarning(unresolved)+"[/yellow]")
	}
	richOut(c.Stdout, "\n[dim]"+plugins.PackShowDryRunFooter()+"[/dim]")
	return 0
}

func cmdPluginsPackExport(c *Ctx) int {
	h := home.Dir()
	name := strArg(c, "name")
	if name == "" {
		name = "my-hermes-pack"
	}
	text, warnings, err := plugins.ExportPack(h, boolArg(c, "enabled_only"), name)
	if err != nil {
		richOut(c.Stderr, "[red]Error:[/red] Could not export pack: "+err.Error())
		return 1
	}
	for _, w := range warnings {
		richOut(c.Stderr, "[yellow]Warning:[/yellow] "+w)
	}
	fmt.Fprint(c.Stdout, text)
	return 0
}

func cmdPluginsPackInstall(c *Ctx) int {
	src := strArg(c, "source")
	pack, err := plugins.LoadPack(src)
	if err != nil {
		return pluginsFail(c, "[red]Error:[/red] "+err.Error())
	}
	resolved := plugins.ResolvePackPlugins(pack, nil)
	plugins.WritePackReview(c.Stdout, pack, resolved)

	// Non-TTY refuse (v1 has no --yes).
	if !stdoutIsTTY(c.Stdout) {
		return pluginsFail(c, "[red]Error:[/red] Pack install requires an interactive terminal to review and confirm the pack contents (no --yes in v1).")
	}
	// TTY path: still exit 70 until full fan-out lands (capability consent + pinned installs).
	_ = boolArg(c, "force")
	_ = pack
	_ = resolved
	return notImplemented(c, "plugins pack install")
}


