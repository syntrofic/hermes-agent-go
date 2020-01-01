package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func init() {
	Register("plugins install", cmdPluginsInstall)
	Register("plugins remove", cmdPluginsRemove)
	Register("plugins rm", cmdPluginsRemove)
	Register("plugins uninstall", cmdPluginsRemove)
	Register("plugins adopt", cmdPluginsAdopt)
	Register("plugins update", cmdPluginsUpdate)
}

func cmdPluginsInstall(c *Ctx) int {
	id := strArg(c, "identifier")
	if id == "" {
		id = strArg(c, "name")
	}
	h := home.Dir()
	var enable *bool
	if boolArg(c, "enable") {
		t := true
		enable = &t
	} else if boolArg(c, "no_enable") {
		f := false
		enable = &f
	}
	opts := plugins.InstallOptions{
		Force:        boolArg(c, "force"),
		Enable:       enable,
		Ref:          strArg(c, "ref"),
		AllowRemoved: boolArg(c, "allow_removed"),
		NoDeps:       boolArg(c, "no_deps"),
		YesDeps:      boolArg(c, "yes_deps"),
	}
	var catalogEntry *plugins.CatalogEntry
	if plugins.LooksLikeCatalogName(id) {
		catalogEntry = plugins.FindCatalogEntryForUser(h, id)
		if catalogEntry == nil {
			return pluginsFail(c, "[red]Error:[/red] "+plugins.CatalogNameNotFoundMessage(id))
		}
		richOut(c.Stdout, plugins.CatalogAnnounceLine(*catalogEntry))
		if !boolArg(c, "brief") {
			fmt.Fprintln(c.Stdout, plugins.EntryCapabilitySummary(*catalogEntry))
		}
		id = catalogEntry.InstallIdentifier()
		if opts.Ref == "" {
			opts.Ref = catalogEntry.SHA
		}
		opts.Catalog = &plugins.CatalogInstallBlock{
			Name: catalogEntry.Name, Repo: catalogEntry.Repo, Tier: catalogEntry.Tier, Pin: catalogEntry.SHA,
		}
	} else {
		richOut(c.Stdout, "[yellow]Warning:[/yellow] custom (unreviewed) source — not from the Hermes catalog.")
	}
	gitURL, subdir, err := plugins.ResolveGitURL(id)
	if err == nil && (strings.HasPrefix(gitURL, "http://") || strings.HasPrefix(gitURL, "file://")) {
		richOut(c.Stdout, "[yellow]Warning:[/yellow] Using insecure/local URL scheme. Consider using https:// or git@ for production installs.")
	}
	if err == nil {
		msg := "[dim]Cloning " + gitURL
		if subdir != "" {
			msg += " (subdir: " + subdir + ")"
		}
		msg += "...[/dim]"
		richOut(c.Stdout, msg)
	}
	var res plugins.InstallResult
	if catalogEntry != nil {
		res, err = plugins.InstallCatalogEntry(context.Background(), h, *catalogEntry, opts)
	} else {
		res, err = plugins.InstallFromGit(context.Background(), h, id, opts)
	}
	if err != nil {
		return pluginsFail(c, "[red]Error:[/red] "+err.Error())
	}
	fmt.Fprint(c.Stdout, plugins.FormatInstallPanel(res.Identifier, res.Target))
	if res.Enabled {
		richOut(c.Stdout, fmt.Sprintf("[green]✓[/green] Plugin [bold]%s[/bold] enabled.", res.InstalledName))
	} else {
		richOut(c.Stdout, "[dim]"+plugins.NotEnabledNotice(res.InstalledName)+"[/dim]")
	}
	fmt.Fprintln(c.Stdout)
	return 0
}

func cmdPluginsRemove(c *Ctx) int {
	name := strArg(c, "name")
	h := home.Dir()
	dir, err := plugins.RequireInstalledPlugin(h, name)
	if err != nil {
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
	res, err := plugins.RemoveUserPlugin(h, name, dir)
	if err != nil {
		return pluginsFail(c, "[red]Error:[/red] "+plugins.CouldNotRemovePluginError(name, err.Error()))
	}
	fmt.Fprintln(c.Stdout)
	richOut(c.Stdout, fmt.Sprintf("[red]✗[/red] Plugin [bold]%s[/bold] removed from %s", name, plugins.UserPluginsDir(h)))
	if res.ClearedMemoryProvider {
		richOut(c.Stdout, "[yellow]"+plugins.MemoryProviderResetHint()+"[/yellow]")
	}
	fmt.Fprintln(c.Stdout)
	return 0
}

func cmdPluginsAdopt(c *Ctx) int {
	name := strArg(c, "name")
	h := home.Dir()
	dir, err := plugins.RequireInstalledPlugin(h, name)
	if err != nil {
		if entry := plugins.FindUser(h, name); entry == nil {
			return pluginsFail(c, plugins.UnknownPluginMessage(name, true, plugins.LeftCoreMovedInstallHint(name)))
		}
		return pluginsFail(c, "[red]Error:[/red] "+err.Error())
	}
	msg, err := plugins.AdoptPlugin(context.Background(), h, name, dir)
	if err != nil {
		m := err.Error()
		if strings.HasPrefix(m, "Error:") {
			richOut(c.Stdout, "[red]Error:[/red]"+m[len("Error:"):])
		} else {
			richOut(c.Stdout, "[red]Error:[/red] "+m)
		}
		return 1
	}
	// "✓ Adopted NAME (source: ..., revision: ...). It is now a tracked git install."
	rest := strings.TrimPrefix(msg, "✓ Adopted ")
	i := strings.Index(rest, " (source:")
	namePart := rest
	tail := ""
	if i >= 0 {
		namePart = rest[:i]
		tail = rest[i:]
	}
	richOut(c.Stdout, fmt.Sprintf("[green]✓[/green] Adopted [bold]%s[/bold]%s", namePart, tail))
	return 0
}

func cmdPluginsUpdate(c *Ctx) int {
	name := strArg(c, "name")
	if name == "" {
		// update-all not in this PR
		return notImplemented(c, "plugins update")
	}
	if boolArg(c, "yes") {
		return pluginsFail(c, "[red]Error:[/red] "+plugins.PluginsUpdateYesWithNameError())
	}
	h := home.Dir()
	dir, err := plugins.RequireInstalledPlugin(h, name)
	if err != nil {
		if entry := plugins.FindUser(h, name); entry == nil {
			return pluginsFail(c, plugins.UnknownPluginMessage(name, true, plugins.LeftCoreMovedInstallHint(name)))
		}
		return pluginsFail(c, "[red]Error:[/red] "+err.Error())
	}
	catalog := plugins.CatalogInstallRecordForDir(h, dir) != nil
	if catalog {
		richOut(c.Stdout, "[dim]"+plugins.CatalogRepinCheckingLine(name)+"[/dim]")
	} else {
		richOut(c.Stdout, "[dim]Updating "+name+"...[/dim]")
	}
	var widenBuf strings.Builder
	out, moved, err := plugins.UpdatePlugin(context.Background(), h, name, dir, plugins.UpdatePluginOptions{
		Force:       boolArg(c, "force"),
		Interactive: stdoutIsTTY(c.Stdout),
		AskYes:      func(prompt string) bool { return askYes(c, prompt) },
		WidenLog:    &widenBuf,
	})
	if widenBuf.Len() > 0 {
		for _, line := range strings.Split(strings.TrimSuffix(widenBuf.String(), "\n"), "\n") {
			switch {
			case strings.HasPrefix(strings.TrimSpace(line), "The new pin of"):
				richOut(c.Stdout, "[yellow]"+line+"[/yellow]")
			case strings.Contains(line, "Non-interactive session: update NOT applied"):
				richOut(c.Stdout, "[yellow]"+strings.TrimSpace(line)+"[/yellow]")
			default:
				fmt.Fprintln(c.Stdout, line)
			}
		}
	}
	if err != nil {
		var consent *plugins.ErrRepinConsentRequired
		if errors.As(err, &consent) {
			return pluginsFail(c, "[yellow]Update of "+name+" not applied:[/yellow] "+err.Error())
		}
		return pluginsFail(c, "[red]Error:[/red] "+err.Error())
	}
	if catalog {
		// out is CatalogAlreadyAtPinLine / CatalogUpdatedToPinLine ("✓ Plugin …").
		rest := strings.TrimPrefix(out, "✓ ")
		richOut(c.Stdout, "[green]✓[/green] "+rest)
		return 0
	}
	if !moved || strings.Contains(out, "Already up to date") {
		richOut(c.Stdout, fmt.Sprintf("[green]✓[/green] Plugin [bold]%s[/bold] is already up to date.", name))
		return 0
	}
	richOut(c.Stdout, fmt.Sprintf("[green]✓[/green] Plugin [bold]%s[/bold] updated.", name))
	if out != "" {
		richOut(c.Stdout, "[dim]"+out+"[/dim]")
	}
	return 0
}
