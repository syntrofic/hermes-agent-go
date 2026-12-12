package cli

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/argparse"
	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/egress"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/rich"
)

// Official hermes_cli/subcommands/egress.py + hermes_cli/proxy_cli.py (v0.23.6).
func init() {
	Register("egress", cmdEgressHelp)
	Register("egress setup", cmdEgressSetup)
	Register("egress start", cmdEgressStart)
	Register("egress stop", cmdEgressStop)
	Register("egress restart", cmdEgressRestart)
	Register("egress reload", cmdEgressReload)
	Register("egress status", cmdEgressStatus)
	Register("egress disable", cmdEgressDisable)
	Register("egress config", cmdEgressConfig)
}

type console struct{ w io.Writer }

func (c console) print(markup string) { io.WriteString(c.w, rich.Print(markup, rich.Width())) }
func (c console) blank()              { io.WriteString(c.w, "\n") }

// parserAt walks the spec tree to the parser for path.
func parserAt(path ...string) *argparse.Parser {
	root, err := Root()
	if err != nil {
		return nil
	}
	cur := root
	for _, n := range path {
		var next *argparse.Parser
		for _, a := range cur.Actions {
			if sp := a.Subparser(n); sp != nil {
				next = sp
				break
			}
		}
		if next == nil {
			return nil
		}
		cur = next
	}
	return cur
}

func cmdEgressHelp(c *Ctx) int {
	if p := parserAt("egress"); p != nil {
		io.WriteString(c.Stdout, p.FormatHelp())
	}
	return 0
}

func egressConfigPath() string { return filepath.Join(home.Dir(), "config.yaml") }

func loadEgressConfig() *pyval.Map {
	cfg, err := config.Load(egressConfigPath())
	if err != nil || cfg == nil {
		return pyval.NewMap()
	}
	return cfg
}

func subMap(m *pyval.Map, k string) *pyval.Map {
	if m == nil {
		return nil
	}
	v, _ := m.Get(k)
	sm, _ := v.(*pyval.Map)
	return sm
}

func mget(m *pyval.Map, k string) (any, bool) {
	if m == nil {
		return nil, false
	}
	return m.Get(k)
}

func mbool(m *pyval.Map, k string, dflt bool) bool {
	if v, ok := mget(m, k); ok {
		return pyTruthy(v)
	}
	return dflt
}

func mstr(m *pyval.Map, k, dflt string) string {
	if v, ok := mget(m, k); ok {
		return pyval.Str(v)
	}
	return dflt
}

func egressYN(v bool) string {
	if v {
		return "[green]yes[/green]"
	}
	return "[dim]no[/dim]"
}

type statusRow struct{ label, value string }

func egressStatusRows(proxyCfg *pyval.Map, s egress.ProxyStatus, yn func(bool) string, dim func(string) string) []statusRow {
	or := func(v, missing string) string {
		if v == "" {
			return dim(missing)
		}
		return v
	}
	proc := dim("(stopped)")
	if s.PID != 0 {
		proc = fmt.Sprintf("pid %d", s.PID)
	}
	return []statusRow{
		{"Enabled", yn(mbool(proxyCfg, "enabled", false))},
		{"Binary", or(s.BinaryPath, "(missing)")},
		{"Binary version", or(s.BinaryVersion, "(unknown)")},
		{"Config", or(s.ConfigPath, "(not generated)")},
		{"CA cert", or(s.CACertPath, "(not generated)")},
		{"Tunnel port", fmt.Sprint(s.TunnelPort)},
		{"Process", proc},
		{"Listening", yn(s.Listening)},
		{"Credential src", mstr(proxyCfg, "credential_source", "env")},
		{"Docker enforce", yn(mbool(proxyCfg, "enforce_on_docker", true))},
	}
}

// renderGridTable is rich Table(show_header=False, box=None, padding=(0, 2)) with a bold first column.
func renderGridTable(rows []statusRow) string {
	w1, w2 := 0, 0
	for _, r := range rows {
		if n := rich.CellLen(rich.PlainMarkup(r.label)); n > w1 {
			w1 = n
		}
		if n := rich.CellLen(rich.PlainMarkup(r.value)); n > w2 {
			w2 = n
		}
	}
	var b strings.Builder
	for _, r := range rows {
		pad1 := strings.Repeat(" ", w1-rich.CellLen(rich.PlainMarkup(r.label)))
		pad2 := strings.Repeat(" ", w2-rich.CellLen(rich.PlainMarkup(r.value)))
		line := "  " + styledInline("[bold]"+escapeMarkup(r.label)+"[/bold]") + pad1 + "  " + "  " + styledInline(r.value) + pad2 + "  "
		b.WriteString(line + "\n")
	}
	return b.String()
}

func escapeMarkup(s string) string { return strings.ReplaceAll(s, "[", "\\[") }

// styledInline renders one markup line without wrapping.
func styledInline(markup string) string {
	return strings.TrimSuffix(rich.Print(markup, 1<<20), "\n")
}

func mappingsTable(ms []egress.TokenMapping, envHeader, hostsHeader string, showTokens bool) string {
	t := rich.Table{Columns: []rich.Column{{Header: envHeader}, {Header: hostsHeader}, {Header: "Proxy token"}}}
	for _, m := range ms {
		tok := m.ProxyToken
		if !showTokens {
			tok = config.MaskSecret(m.ProxyToken)
		}
		t.Rows = append(t.Rows, []string{escapeMarkup(m.RealEnvName), escapeMarkup(strings.Join(m.Hosts, ", ")), escapeMarkup(tok)})
	}
	return t.Render(rich.Width())
}

// panelFit is rich Panel.fit(text, border_style=...) (ROUNDED box, padding (0, 1)).
func panelFit(lines []string, border string) string {
	w := 0
	for _, l := range lines {
		if n := rich.CellLen(rich.PlainMarkup(l)); n > w {
			w = n
		}
	}
	bs := func(s string) string { return styledInline("[" + border + "]" + s + "[/" + border + "]") }
	var b strings.Builder
	b.WriteString(bs("╭"+strings.Repeat("─", w+2)+"╮") + "\n")
	for _, l := range lines {
		pad := strings.Repeat(" ", w-rich.CellLen(rich.PlainMarkup(l)))
		b.WriteString(bs("│") + " " + styledInline(l) + pad + " " + bs("│") + "\n")
	}
	b.WriteString(bs("╰"+strings.Repeat("─", w+2)+"╯") + "\n")
	return b.String()
}

func egressStep(con console, n int, title string) {
	con.blank()
	con.print(fmt.Sprintf("[bold]Step %d[/bold]  %s", n, title))
}

func egressRefuse(con console, reason, hint string) int {
	con.print("[red]✗ Refusing to start: " + reason + "[/red]")
	con.print("  " + hint)
	return 1
}

// consoleSafe is hermes_cli._secrets_common.console_safe.
func consoleSafe(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r < 0x20 && r != '\t' && r != '\n') || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			continue
		}
		b.WriteRune(r)
	}
	return escapeMarkup(b.String())
}

func egressPrompt(c *Ctx, text string) string {
	io.WriteString(c.Stdout, text)
	line, err := bufio.NewReader(c.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(line))
}

func cmdEgressSetup(c *Ctx) int {
	con := console{c.Stdout}
	io.WriteString(c.Stdout, panelFit([]string{
		"[bold]iron-proxy setup[/bold]", "",
		"Routes outbound sandbox traffic through a local TLS-intercepting",
		"proxy so prompt-injected agents never see real provider API keys.", "",
		"[dim]Project: https://github.com/ironsh/iron-proxy  (Apache-2.0)[/dim]",
	}, "cyan"))
	env := egress.ProcessEnv()
	// Step 1
	egressStep(con, 1, "Install the iron-proxy binary")
	bin := egress.FindIronProxy()
	if bin == "" {
		con.print("  No iron-proxy on PATH — downloading…")
		b, err := egress.InstallIronProxy()
		if err != nil {
			con.print("  [red]✗ install failed: " + err.Error() + "[/red]")
			return 1
		}
		bin = b
	}
	ver := egress.Version(bin)
	if ver == "" {
		ver = "(version unknown)"
	}
	con.print("  [green]✓[/green] " + bin + "  " + ver)
	// Step 2
	egressStep(con, 2, "Generate a CA cert")
	crt, key, err := egress.EnsureCACert()
	if err != nil {
		con.print("  [red]✗ CA generation failed: " + err.Error() + "[/red]")
		return 1
	}
	con.print("  [green]✓[/green] " + crt)
	// Step 3
	mappings := egressMintTokens(c, con, env)
	if mappings == nil {
		return 1
	}
	// Step 4
	proxyCfg := egressWriteConfig(c, con, mappings, crt, key)
	if proxyCfg == nil {
		return 1
	}
	egressRestartDaemon(c, con, proxyCfg, env)
	con.blank()
	con.print("[green]✓ iron-proxy is configured.[/green]  Sandboxes will route outbound traffic through it.")
	con.print("  Start:   [cyan]hermes egress start[/cyan]\n" +
		"  Restart: [cyan]hermes egress restart[/cyan]  (after any re-setup)\n" +
		"  Reload:  [cyan]hermes egress reload[/cyan]   (apply ruleset edits in-place, no restart)\n" +
		"  Status:  [cyan]hermes egress status[/cyan]\n" +
		"  Stop:    [cyan]hermes egress stop[/cyan]\n" +
		"  Disable: [cyan]hermes egress disable[/cyan]")
	return 0
}

func egressBitwardenNames(con console, env egress.Env) ([]string, bool) {
	cfg := loadEgressConfig()
	bw := subMap(subMap(cfg, "secrets"), "bitwarden")
	if !mbool(bw, "enabled", false) {
		con.print("  [red]✗ --from-bitwarden requested but secrets.bitwarden.enabled is false.[/red]")
		con.print("  Run `hermes secrets bitwarden setup` first, or omit --from-bitwarden.")
		return nil, false
	}
	tokenEnv := mstr(bw, "access_token_env", "BWS_ACCESS_TOKEN")
	token := strings.TrimSpace(env[tokenEnv])
	if token == "" {
		con.print("  [red]✗ --from-bitwarden requested but " + tokenEnv + " is not set in the environment.[/red]")
		return nil, false
	}
	secrets, _, err := egress.FetchBitwardenSecrets(token, mstr(bw, "project_id", ""))
	if err != nil {
		con.print("  [red]✗ Could not enumerate Bitwarden secrets: " + consoleSafe(err.Error()) + "[/red]")
		con.print("  Either fix the Bitwarden config and retry, or rerun setup " +
			"without --from-bitwarden (the proxy will read secrets from the host process env at start time).")
		return nil, false
	}
	var names []string
	for k := range secrets {
		names = append(names, k)
	}
	if len(names) == 0 {
		con.print("  [red]✗ Bitwarden returned an empty secrets list.[/red]\n" +
			"  Check the project_id in secrets.bitwarden and the BWS access-token's project scope.")
		return nil, false
	}
	con.print(fmt.Sprintf("  Pulled %d env names from Bitwarden.", len(names)))
	return names, true
}

func egressMintTokens(c *Ctx, con console, env egress.Env) []egress.TokenMapping {
	egressStep(con, 3, "Mint proxy tokens for known providers")
	var available []string
	if boolArg(c, "from_bitwarden") {
		names, ok := egressBitwardenNames(con, env)
		if !ok {
			return nil
		}
		available = names
	}
	// The official CLI already loaded ~/.hermes/.env into os.environ at startup, so the
	// "Loaded N provider key name(s)" backfill never finds anything new (egress.ProcessEnv).
	discovered := egress.DiscoverProviderMappings(available, env)
	existing := egress.LoadMappings()
	rotate := boolArg(c, "rotate_tokens")
	if rotate && len(existing) > 0 {
		if stdinIsTTY(c.Stdin) {
			con.print("[yellow]⚠[/yellow]  --rotate-tokens will invalidate proxy " +
				"tokens in every running Hermes sandbox.  They will start 401-ing against upstreams until restarted.")
			if egressPrompt(c, "Type 'rotate' to confirm: ") != "rotate" {
				con.print("[yellow]Cancelled.[/yellow]")
				return nil
			}
		}
		state := egress.StateDir()
		src := filepath.Join(state, "mappings.json")
		if b, err := os.ReadFile(src); err == nil {
			st, _ := os.Stat(src)
			backup := filepath.Join(state, "mappings.json.rotated-"+time.Now().Format("20060102T150405"))
			if err := os.WriteFile(backup, b, st.Mode().Perm()); err != nil {
				con.print("  [yellow]Could not back up mappings before rotation: " + err.Error() + "[/yellow]")
			} else {
				os.Chmod(backup, st.Mode().Perm())
				os.Chtimes(backup, st.ModTime(), st.ModTime())
				con.print("  [dim]backup: " + backup + "[/dim]")
			}
		}
	} else if rotate {
		con.print("[dim]Note: --rotate-tokens is a no-op on first-time setup (no existing tokens to rotate).[/dim]")
	}
	mappings := egress.MergeMappings(existing, discovered, rotate)
	if len(mappings) == 0 {
		con.print("  [yellow]No known provider API keys found in env/Bitwarden.[/yellow]")
		con.print("  Set at least one of these and rerun setup:")
		for _, n := range egress.BearerProviderNames() {
			con.print("    - " + n)
		}
		return nil
	}
	if unc := egress.DiscoverUncoveredProviders(available, env); len(unc) > 0 {
		con.blank()
		con.print("  [yellow]⚠[/yellow]  Detected provider env vars that the proxy does not yet cover:")
		for _, n := range unc {
			con.print("    - " + n)
		}
		con.print("  [dim]These providers use request signing or SDK-minted " +
			"OAuth (SigV4, service-account files) and will hold real " +
			"credentials inside the sandbox.  Egress isolation is INCOMPLETE for these.[/dim]")
	}
	io.WriteString(c.Stdout, mappingsTable(mappings, "Provider env", "Upstream hosts", false))
	return mappings
}

func egressWriteConfig(c *Ctx, con console, mappings []egress.TokenMapping, crt, key string) *pyval.Map {
	egressStep(con, 4, "Write config and persist mappings")
	path := egressConfigPath()
	cfg, err := config.LoadForSave(path)
	if err != nil {
		cfg = pyval.NewMap()
	}
	proxyCfg := subMap(cfg, "proxy")
	if proxyCfg == nil {
		proxyCfg = pyval.NewMap()
		cfg.Set("proxy", proxyCfg)
	}
	var tunnelPort int
	if v, ok := c.Args["tunnel_port"]; ok && v != nil {
		tp := intArg(c, "tunnel_port", 0)
		if tp < 1 || tp > 65534 {
			con.print("  [red]✗ --tunnel-port must be between 1 and 65534 (the plain-HTTP listener uses port+1).[/red]")
			return nil
		}
		tunnelPort = tp
	} else {
		tunnelPort = egress.DefaultTunnelPort
		if v, ok := proxyCfg.Get("tunnel_port"); ok {
			fmt.Sscan(pyval.Str(v), &tunnelPort)
		}
	}
	proxyCfg.Set("tunnel_port", int64(tunnelPort))
	allowed := append([]string{}, egress.DefaultAllowedHosts...)
	if v, ok := proxyCfg.Get("extra_allowed_hosts"); ok {
		if xs, ok := v.([]any); ok {
			for _, x := range xs {
				h := pyval.Str(x)
				if !containsStr(egress.DefaultAllowedHosts, h) {
					allowed = append(allowed, h)
				}
			}
		}
	}
	audit := filepath.Join(egress.StateDir(), "audit.log")
	auditOK := true
	if err := egress.EnsureAuditLog(audit); err != nil {
		auditOK = false
		con.print("  [yellow]⚠ " + err.Error() + "[/yellow]")
	}
	opts := egress.ConfigOptions{CACert: crt, CAKey: key, TunnelPort: tunnelPort, AllowedHosts: allowed}
	if v, ok := proxyCfg.Get("upstream_deny_cidrs"); ok && v != nil {
		opts.DenySet = true
		opts.UpstreamDenyCIDRs = []string{}
		if xs, ok := v.([]any); ok {
			for _, x := range xs {
				opts.UpstreamDenyCIDRs = append(opts.UpstreamDenyCIDRs, pyval.Str(x))
			}
		}
	}
	cfgPath, err := egress.WriteProxyConfig(egress.BuildProxyConfig(mappings, opts))
	if err != nil {
		con.print("  [red]✗ " + err.Error() + "[/red]")
		return nil
	}
	mapPath, err := egress.WriteMappings(mappings)
	if err != nil {
		con.print("  [red]✗ " + err.Error() + "[/red]")
		return nil
	}
	egress.EnsureManagementToken()
	con.print("  [green]✓[/green] config:   " + cfgPath)
	con.print("  [green]✓[/green] mappings: " + mapPath)
	if auditOK {
		con.print("  [green]✓[/green] audit log: " + audit + " " +
			"[dim](reserved — not written by iron-proxy v0.39; " +
			"per-request records land in iron-proxy.log)[/dim]")
	}
	proxyCfg.Set("enabled", true)
	if _, ok := proxyCfg.Get("auto_install"); !ok {
		proxyCfg.Set("auto_install", true)
	}
	if _, ok := proxyCfg.Get("enforce_on_docker"); !ok {
		proxyCfg.Set("enforce_on_docker", true)
	}
	existing, _ := proxyCfg.Get("credential_source")
	switch {
	case boolArg(c, "from_bitwarden"):
		proxyCfg.Set("credential_source", "bitwarden")
	case boolArg(c, "no_bitwarden"):
		proxyCfg.Set("credential_source", "env")
		if existing == "bitwarden" {
			con.print("[yellow]Switched credential_source from bitwarden to env.[/yellow]")
		}
	case existing == "bitwarden":
		con.print("[dim]Keeping credential_source=bitwarden from existing config. " +
			"Pass --no-bitwarden to switch to env-based credentials.[/dim]")
	default:
		proxyCfg.Set("credential_source", "env")
	}
	if err := config.SaveConfig(path, cfg); err != nil {
		con.print("  [red]✗ " + err.Error() + "[/red]")
		return nil
	}
	return proxyCfg
}

func containsStr(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

func egressRestartDaemon(c *Ctx, con console, proxyCfg *pyval.Map, env egress.Env) {
	wasRunning := egress.GetStatus().PID != 0
	if wasRunning {
		egress.StopProxy()
	}
	pref, set := c.Args["restart"].(bool)
	doRestart := false
	switch {
	case set:
		doRestart = pref
	case wasRunning:
		if stdinIsTTY(c.Stdin) {
			a := egressPrompt(c, "  Restart the running proxy now with the new config? [Y/n] ")
			doRestart = a == "" || a == "y" || a == "yes"
		} else {
			doRestart = true
		}
	}
	if doRestart {
		st, err := egress.StartProxy(egress.StartOptions{InstallIfMissing: mbool(proxyCfg, "auto_install", true), Env: env})
		if err != nil {
			con.print("  [yellow]⚠ could not start iron-proxy with the new config: " + err.Error() + "[/yellow]")
			con.print("  Run [cyan]hermes egress start[/cyan] manually before launching new Docker sandboxes.")
			return
		}
		listening := "not yet listening"
		if st.Listening {
			listening = "listening"
		}
		verb := "started"
		if wasRunning {
			verb = "restarted"
		}
		con.print(fmt.Sprintf("  [green]✓[/green] %s iron-proxy with the new config (pid=%d, port=%d, %s)", verb, st.PID, st.TunnelPort, listening))
	} else if wasRunning {
		con.print("  [yellow]⚠ stopped the running iron-proxy; config or tokens " +
			"changed.  Run [cyan]hermes egress restart[/cyan] (or " +
			"[cyan]start[/cyan]) before launching new Docker sandboxes.[/yellow]")
	}
}

func cmdEgressStart(c *Ctx) int {
	con := console{c.Stdout}
	env := egress.ProcessEnv()
	cfg := loadEgressConfig()
	proxyCfg := subMap(cfg, "proxy")
	if !mbool(proxyCfg, "enabled", false) {
		con.print("[yellow]proxy.enabled is false — run `hermes egress setup` first.[/yellow]")
		return 1
	}
	source := mstr(proxyCfg, "credential_source", "env")
	bwRaw, bwPresent := mget(subMap(cfg, "secrets"), "bitwarden")
	bw, _ := bwRaw.(*pyval.Map)
	refreshBW := source == "bitwarden" && bwPresent && bwRaw != nil && mbool(bw, "enabled", false)
	if source == "bitwarden" && !refreshBW {
		if mbool(proxyCfg, "allow_env_fallback", false) {
			con.print("[yellow]⚠ credential_source=bitwarden but secrets.bitwarden is disabled or missing — falling back " +
				"to host-env secrets (allow_env_fallback=true).  Rotated Bitwarden keys will NOT propagate.[/yellow]")
		} else {
			return egressRefuse(con,
				"proxy.credential_source is 'bitwarden' but secrets.bitwarden is disabled or missing.",
				"Re-enable it (`secrets.bitwarden.enabled: true`), switch "+
					"back to env credentials with `hermes egress setup "+
					"--no-bitwarden`, or set `proxy.allow_env_fallback: true` to opt into the host-env fallback.")
		}
	}
	var bwCfg *pyval.Map
	if refreshBW && bw != nil {
		bwCfg = pyval.NewMap()
		for _, k := range bw.Keys {
			bwCfg.Set(k, bw.M[k])
		}
		bwCfg.Set("allow_env_fallback", mbool(proxyCfg, "allow_env_fallback", false))
		tokenEnv := mstr(bwCfg, "access_token_env", "BWS_ACCESS_TOKEN")
		if strings.TrimSpace(env[tokenEnv]) == "" {
			return egressRefuse(con,
				"credential_source=bitwarden but "+tokenEnv+" is not set in the environment.",
				"Either export the access token, or run "+
					"`hermes egress setup --no-bitwarden` to switch back to env-based credentials.")
		}
		if !pyTruthy(func() any { v, _ := bwCfg.Get("project_id"); return v }()) {
			return egressRefuse(con,
				"credential_source=bitwarden but secrets.bitwarden.project_id is empty.",
				"Run `hermes secrets bitwarden setup` to configure the "+
					"project, or switch back via `hermes egress setup --no-bitwarden`.")
		}
	}
	st, err := egress.StartProxy(egress.StartOptions{
		InstallIfMissing: mbool(proxyCfg, "auto_install", true), RefreshBitwarden: refreshBW, Bitwarden: bwCfg, Env: env})
	if err != nil {
		con.print("[red]✗ failed to start iron-proxy:[/red] " + consoleSafe(err.Error()))
		return 1
	}
	if st.PID == 0 {
		con.print("[red]✗ iron-proxy did not come up cleanly[/red]")
		return 1
	}
	listening := "[yellow]not yet listening[/yellow]"
	if st.Listening {
		listening = "[green]listening[/green]"
	}
	con.print(fmt.Sprintf("[green]✓[/green] iron-proxy running  pid=%d  port=%d  %s", st.PID, st.TunnelPort, listening))
	return 0
}

func cmdEgressStop(c *Ctx) int {
	con := console{c.Stdout}
	if egress.StopProxy() {
		con.print("[green]✓[/green] iron-proxy stopped")
	} else {
		con.print("[dim]iron-proxy was not running[/dim]")
	}
	return 0
}

func cmdEgressRestart(c *Ctx) int {
	if egress.StopProxy() {
		console{c.Stdout}.print("[dim]stopped the running iron-proxy[/dim]")
	}
	return cmdEgressStart(c)
}

func cmdEgressReload(c *Ctx) int {
	con := console{c.Stdout}
	if err := egress.ReloadProxy(); err != nil {
		con.print("[red]✗ reload failed:[/red] " + err.Error())
		return 1
	}
	con.print("[green]✓[/green] iron-proxy ruleset reloaded in-place (no restart, connections preserved)")
	con.print("[dim]Note: new upstream secrets (rotated keys, new providers) " +
		"still need `hermes egress restart` — the daemon reads real " +
		"credentials from its environment at spawn time.[/dim]")
	return 0
}

func cmdEgressStatus(c *Ctx) int {
	con := console{c.Stdout}
	env := egress.ProcessEnv()
	proxyCfg := subMap(loadEgressConfig(), "proxy")
	st := egress.GetStatus()
	io.WriteString(c.Stdout, renderGridTable(egressStatusRows(proxyCfg, st, egressYN, func(t string) string { return "[dim]" + t + "[/dim]" })))
	show := boolArg(c, "show_tokens")
	if ms := egress.LoadMappings(); len(ms) > 0 {
		con.blank()
		con.print("[bold]Token mappings[/bold]")
		io.WriteString(c.Stdout, mappingsTable(ms, "Real env", "Upstream", show))
		if show {
			con.print("[yellow]⚠[/yellow]  proxy tokens just printed in full — " +
				"they may persist in your shell history.  Consider clearing it after this command.")
		}
	}
	if unc := egress.DiscoverUncoveredProviders(nil, env); len(unc) > 0 {
		con.blank()
		con.print("[yellow]Uncovered providers[/yellow] (real credentials still visible inside the sandbox):")
		for _, n := range unc {
			con.print("  - " + n)
		}
	}
	return 0
}

func cmdEgressDisable(c *Ctx) int {
	con := console{c.Stdout}
	path := egressConfigPath()
	cfg, err := config.LoadForSave(path)
	if err != nil {
		cfg = pyval.NewMap()
	}
	proxyCfg := subMap(cfg, "proxy")
	if proxyCfg == nil {
		proxyCfg = pyval.NewMap()
		cfg.Set("proxy", proxyCfg)
	}
	if !mbool(proxyCfg, "enabled", false) {
		con.print("[dim]proxy.enabled was already false.[/dim]")
		return 0
	}
	proxyCfg.Set("enabled", false)
	if err := config.SaveConfig(path, cfg); err != nil {
		fmt.Fprintln(c.Stderr, err)
		return 1
	}
	con.print("[green]✓[/green] proxy.enabled set to false")
	if egress.GetStatus().PID != 0 {
		con.print("  iron-proxy is still running — stop it with [cyan]hermes egress stop[/cyan] if you want it down too.")
	}
	return 0
}

func cmdEgressConfig(c *Ctx) int {
	con := console{c.Stdout}
	st := egress.GetStatus()
	if st.ConfigPath == "" {
		con.print("[yellow](no config generated — run `hermes egress setup`)[/yellow]")
		return 1
	}
	con.print(st.ConfigPath)
	return 0
}
