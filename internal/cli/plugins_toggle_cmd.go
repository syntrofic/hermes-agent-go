package cli

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/plugins"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func init() {
	Register("plugins", cmdPluginsToggle)
	Register("plugins enable", cmdPluginsEnable)
	Register("plugins disable", cmdPluginsDisable)
	Register("plugins auto-update", cmdPluginsAutoUpdate)
	Register("plugins autoupdate", cmdPluginsAutoUpdate)
}

// cmdPluginsToggle is official cmd_toggle. The curses composite UI is the interactive half;
// without a terminal official prints the dim notice and returns 0 without touching config.
func cmdPluginsToggle(c *Ctx) int {
	if f, ok := c.Stdin.(*os.File); !ok || !isTTY(f) {
		richOut(c.Stdout, "[dim]Interactive mode requires a terminal.[/dim]")
		return 0
	}
	// The curses composite selector (_run_composite_ui) is not ported: on a terminal this stays
	// the explicit exit-70 path; `plugins enable` / `plugins disable` are the real toggles.
	return notImplemented(c, "plugins")
}

// pluginsFail is official plugins_cmd._fail: print the markup and exit 1.
func pluginsFail(c *Ctx, markup string) int {
	richOut(c.Stdout, markup)
	return 1
}

func unknownPluginMarkup(name string) string {
	return plugins.UnknownPluginMessage(name, false, plugins.LeftCoreMovedInstallHint(name))
}

func legacyRelayMarkup(plugin string) string {
	return fmt.Sprintf("[red]Plugin '%s' was removed.[/red] Relay lifecycle is owned "+
		"by Hermes core; configure a standard user or system Relay plugins.toml, or use "+
		"%s for an explicit user-file override.", plugin, plugins.RelayPluginsConfigEnv)
}

// cmdPluginsEnable is official cmd_enable.
func cmdPluginsEnable(c *Ctx) int {
	name := strArg(c, "name")
	h := home.Dir()
	var allow *bool
	if boolArg(c, "allow_tool_override") {
		t := true
		allow = &t
	} else if boolArg(c, "no_allow_tool_override") {
		f := false
		allow = &f
	}
	if plugins.IsLegacyRelayPluginKey(name) {
		return pluginsFail(c, legacyRelayMarkup(name))
	}
	entry := plugins.FindUser(h, name)
	if entry == nil {
		return pluginsFail(c, unknownPluginMarkup(name))
	}
	key, source := entry.Key, entry.Source
	if plugins.IsLegacyRelayPluginKey(key) {
		return pluginsFail(c, legacyRelayMarkup(key))
	}
	if source != "bundled" {
		if msg := plugins.RefuseIfInstalledRemoved(h, entry.Name, entry.Dir); msg != "" {
			return pluginsFail(c, "[red]Error:[/red] "+msg)
		}
	}
	changed, err := plugins.Activate(h, key, true)
	if err != nil {
		return pluginsFail(c, "[red]Error:[/red] "+err.Error())
	}
	if changed {
		richOut(c.Stdout, fmt.Sprintf("[green]✓[/green] Plugin [bold]%s[/bold] enabled.", key))
		if hint := plugins.ReportActivation(h, key); hint != "" {
			richOut(c.Stdout, "[dim]"+hint+"[/dim]")
		}
	} else {
		richOut(c.Stdout, fmt.Sprintf("[dim]Plugin '%s' is already enabled.[/dim]", key))
	}
	if source != "bundled" {
		if code := enableConsent(c, h, key, allow); code != 0 {
			return code
		}
	}
	// _toggle_plugin_toolset: the toolset key is only known once Python plugin code registers its
	// tools, which hermes-agent-go never runs (D10); saved platform_toolsets lists stay as they are.
	return 0
}

// enableConsent is official _enable_consent.
func enableConsent(c *Ctx, h, key string, allow *bool) int {
	if declared := plugins.DeclaredCapabilitiesFor(h, key); len(declared) > 0 {
		if code := runCapabilityConsent(c, h, key, declared, "enable"); code != 0 {
			return code
		}
	}
	if allow != nil {
		return resolveToolOverrideGrant(c, h, key, *allow)
	}
	return 0
}

// runCapabilityConsent is official _run_capability_consent (fail closed without a TTY).
func runCapabilityConsent(c *Ctx, h, id string, declared []string, context string) int {
	pending := plugins.PendingCapabilities(plugins.PluginEntryConfig(h, id), declared)
	if len(pending) == 0 {
		if err := plugins.RecordConsent(h, id, nil, declared); err != nil {
			return pluginsFail(c, "[red]Error:[/red] "+err.Error())
		}
		return 0
	}
	verb := "now requests"
	if context == "install" {
		verb = "requests"
	}
	richOut(c.Stdout, fmt.Sprintf("\n  [yellow]Plugin [bold]%s[/bold] %s the following capabilities:[/yellow]", id, verb))
	for _, capID := range pending {
		richOut(c.Stdout, fmt.Sprintf("    [bold]%s[/bold] — %s", capID, plugins.CapabilityDescription(capID)))
	}
	richOut(c.Stdout, "  [dim]Granting trusts the plugin author with these host surfaces. "+
		"This is consent, not a sandbox — plugins run as regular Python in-process.[/dim]")
	f, ok := c.Stdin.(*os.File)
	if !ok || !isTTY(f) {
		richOut(c.Stdout, "  [yellow]Non-interactive session: capabilities NOT granted "+
			"(fail closed).[/yellow] Run "+
			fmt.Sprintf("`hermes plugins capabilities %s` to review and ", id)+
			fmt.Sprintf("`hermes plugins enable %s` to grant interactively.", id))
		return 0
	}
	if askYes(c, "  Grant these capabilities? [y/N] ") {
		if err := plugins.RecordConsent(h, id, pending, declared); err != nil {
			return pluginsFail(c, "[red]Error:[/red] "+err.Error())
		}
		richOut(c.Stdout, fmt.Sprintf("  [green]✓[/green] Granted: %s ([dim]plugins.entries.%s.granted_capabilities[/dim])",
			strings.Join(pending, ", "), id))
		return 0
	}
	richOut(c.Stdout, fmt.Sprintf("  [dim]Declined. %s stays enabled with these capabilities "+
		"off; it should degrade gracefully (ctx.has_capability()). Re-run "+
		"`hermes plugins enable %s` to grant later.[/dim]", id, id))
	return 0
}

// askYes is official _ask_yes: one y/N question; EOF counts as no.
func askYes(c *Ctx, prompt string) bool {
	fmt.Fprint(c.Stdout, prompt)
	line, err := bufio.NewReader(c.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return false
	}
	a := strings.ToLower(strings.TrimSpace(line))
	return a == "y" || a == "yes"
}

// resolveToolOverrideGrant is official _resolve_tool_override_grant with an explicit flag.
func resolveToolOverrideGrant(c *Ctx, h, key string, allow bool) int {
	if err := plugins.SetEntryFlag(h, key, "allow_tool_override", allow); err != nil {
		return pluginsFail(c, "[red]Error:[/red] "+err.Error())
	}
	if allow {
		richOut(c.Stdout, fmt.Sprintf("[green]✓[/green] Granted [bold]%s[/bold] permission to "+
			"override built-in tools ([dim]plugins.entries.%s.allow_tool_override: true[/dim]).", key, key))
	} else {
		richOut(c.Stdout, fmt.Sprintf("[dim]%s may not override built-in tools. Re-run "+
			"`hermes plugins enable %s --allow-tool-override` to grant this later.[/dim]", key, key))
	}
	return 0
}

// cmdPluginsDisable is official cmd_disable.
func cmdPluginsDisable(c *Ctx) int {
	name := strArg(c, "name")
	h := home.Dir()
	entry := plugins.FindUser(h, name)
	if entry == nil {
		return pluginsFail(c, unknownPluginMarkup(name))
	}
	key := entry.Key
	changed, err := plugins.Activate(h, key, false)
	if err != nil {
		return pluginsFail(c, "[red]Error:[/red] "+err.Error())
	}
	if !changed {
		richOut(c.Stdout, fmt.Sprintf("[dim]Plugin '%s' is already disabled.[/dim]", key))
		return 0
	}
	richOut(c.Stdout, fmt.Sprintf("[yellow]⊘[/yellow] Plugin [bold]%s[/bold] disabled.", key))
	hint := plugins.GatewayReloadHint(plugins.ReloadRunningGateway(h), key)
	richOut(c.Stdout, "[dim]"+hint+"[/dim]")
	return 0
}

// cmdPluginsAutoUpdate is official _action_auto_update (auto_update_state / set_auto_update).
func cmdPluginsAutoUpdate(c *Ctx) int {
	h := home.Dir()
	cfgPath := home.ConfigPath()
	if state := strArg(c, "state"); state != "" {
		if home.Managed(h) {
			return pluginsFail(c, "[red]Error:[/red] "+plugins.ManagedAutoUpdateRefuse())
		}
		if err := config.WriteConfigKeys(cfgPath, config.KV{Key: "plugins.auto_apply", Value: state == "on"}); err != nil {
			return pluginsFail(c, "[red]Error:[/red] "+err.Error())
		}
		if state == "on" {
			_ = os.Remove(filepath.Join(h, "plugin-update-checks", "last-run"))
		}
	}
	autoApply, hours := autoUpdateState(cfgPath)
	word := "[dim]off[/dim]"
	if autoApply {
		word = "[green]on[/green]"
	}
	cadence := "the gateway's check is off: plugins.auto_update_check_hours is 0"
	if hours > 0 {
		cadence = fmt.Sprintf("checked every %sh by the gateway", strconv.FormatFloat(hours, 'g', 6, 64))
	}
	richOut(c.Stdout, fmt.Sprintf("Plugin auto-update: %s (%s; updates load in new sessions)", word, cadence))
	return 0
}

// autoUpdateState is official plugins_cadence auto_apply_enabled / check_interval_hours.
func autoUpdateState(cfgPath string) (bool, float64) {
	user, err := config.LoadUser(cfgPath)
	if err != nil || user == nil {
		return false, 24
	}
	p, _ := user.M["plugins"].(*pyval.Map)
	if p == nil {
		return false, 24
	}
	autoApply := pyTruthy(p.M["auto_apply"])
	hours := 24.0
	switch v := p.M["auto_update_check_hours"].(type) {
	case nil:
	case bool:
		hours = 0
		if v {
			hours = 1
		}
	case int:
		hours = float64(v)
	case int64:
		hours = float64(v)
	case float64:
		hours = v
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
			hours = f
		}
	}
	if hours < 0 {
		hours = 0
	}
	return autoApply, hours
}
