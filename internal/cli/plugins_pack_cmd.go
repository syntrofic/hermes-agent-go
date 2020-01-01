package cli

import (
	"context"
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

	if !stdoutIsTTY(c.Stdout) {
		return pluginsFail(c, "[red]Error:[/red] Pack install requires an interactive terminal to review and confirm the pack contents (no --yes in v1).")
	}
	if !askYes(c, plugins.PackInstallConfirmPrompt(len(resolved), pack.Name)) {
		return pluginsFail(c, "[dim]"+plugins.PackInstallAbortedMessage()+"[/dim]")
	}
	force := boolArg(c, "force")
	results := plugins.InstallPackPlugins(context.Background(), home.Dir(), pack, resolved, plugins.PackInstallOptions{
		Force:       force,
		Interactive: true, // pack install already gated on TTY above
		AskYes:      func(prompt string) bool { return askYes(c, prompt) },
	}, c.Stdout)
	ok, failed := 0, 0
	for _, r := range results {
		if r.OK {
			ok++
		} else {
			failed++
		}
	}
	fmt.Fprintln(c.Stdout)
	richOut(c.Stdout, "[bold]"+plugins.PackInstallSummaryLine(pack.Name, ok, failed)+"[/bold]")
	if ok > 0 {
		for _, line := range plugins.PackInstallRestartHintLines() {
			richOut(c.Stdout, "[dim]"+line+"[/dim]")
		}
	}
	if failed > 0 {
		return 1
	}
	return 0
}


