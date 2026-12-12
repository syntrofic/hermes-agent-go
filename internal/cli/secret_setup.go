package cli

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/rich"
)

func validSecretServer(server string) bool {
	return server == "" || (validRelayURL(server) && !strings.Contains(server, "?"))
}

func (s *secretSource) storeToken() bool {
	if s.token == "" || strings.ContainsAny(s.token, "\r\n\x00") || !secretEnvAllowed(s.tokenEnv) || config.SaveEnvValue(s.tokenEnv, s.token) != nil {
		s.fail("Could not store the token in .env.")
		return false
	}
	return true
}

func (s *secretSource) rotate() int {
	flag := "access_token"
	if s.onepassword {
		flag = "token"
	}
	s.token = strings.TrimSpace(strArg(s.c, flag))
	if s.token == "" {
		if !stdinIsTerminal(s.c.Stdin) {
			return s.fail("No TTY — pass the token with --" + strings.ReplaceAll(flag, "_", "-") + ".")
		}
		if s.onepassword {
			s.print("Create a new service-account token at https://my.1password.com → Developer → Service Accounts.\n")
		} else {
			s.print("Create a new token in the Bitwarden web app:\n  Secrets Manager → Machine accounts → [your account] → Access tokens → Create access token\n")
		}
		s.token, _ = whatsappInput(s.c, "Paste new token ("+s.tokenEnv+")", true)
		if s.token == "" {
			return s.fail("Empty token, aborting.")
		}
	}
	if !s.onepassword && !strings.HasPrefix(s.token, "0.") {
		s.print("[yellow]Warning: token doesn't start with '0.' — usually that means you pasted something other than a BSM access token.[/yellow]")
	}
	if !boolArg(s.c, "no_verify") {
		if s.onepassword {
			if s.binary == "" {
				return s.fail("op CLI not found — install it (" + opDocs + ") or re-run with --no-verify to store anyway.")
			}
			s.print("Verifying with `op whoami`…")
			who, err := s.identity()
			if err != nil {
				return s.fail("✗ op did not accept the token — nothing was changed.")
			}
			s.print("[green]✓ Token accepted[/green] (" + consoleSafe(who) + ").")
		} else {
			if s.binary == "" && mbool(s.section, "auto_install", true) {
				s.binary, _ = installBWS()
			}
			if s.binary == "" {
				return s.fail("bws binary not available — cannot verify.  Re-run with --no-verify to store anyway.")
			}
			s.print("Verifying against Bitwarden…")
			projects, err := s.projects()
			if err != nil {
				return s.fail("✗ Token verification failed — nothing was changed.")
			}
			label := "projects"
			if len(projects) == 1 {
				label = "project"
			}
			s.print(fmt.Sprintf("[green]✓ Token accepted[/green] (%d %s visible).", len(projects), label))
			project := mstr(s.section, "project_id", "")
			if project != "" && len(projects) > 0 && !slices.ContainsFunc(projects, func(p bwsProject) bool { return p.ID == project }) {
				s.print("[yellow]Warning: configured project " + consoleSafe(project) + " is not visible to this machine account.  Grant it access in the Bitwarden web app or re-run `hermes secrets bitwarden setup` to pick a different project.[/yellow]")
			}
		}
	}
	if !s.storeToken() {
		return 1
	}
	s.print("[green]✓[/green] stored in " + consoleSafe(home.EnvPath()) + " as " + s.tokenEnv + ".  Takes effect on the next Hermes invocation.")
	if !s.enabled {
		if s.onepassword {
			s.print("[yellow]Note: the 1Password integration is currently disabled — run `hermes secrets onepassword setup` to turn it on.[/yellow]")
		} else {
			s.print("[yellow]Note: the Bitwarden integration is currently disabled — run `hermes secrets bitwarden setup` (or set secrets.bitwarden.enabled: true) to turn it on.[/yellow]")
		}
	}
	return 0
}

func (s *secretSource) setupOP(pin string) int {
	fmt.Fprint(s.w, panelFit([]string{"[bold]1Password secret source setup[/bold]", "", "Hermes resolves [cyan]op://vault/item/field[/cyan] references through your", "already-installed, already-authenticated 1Password CLI (`op`).", "", "Don't have it yet? Install + sign in: [cyan]" + opDocs + "[/cyan]"}, "cyan"))
	egressStep(s.console, 1, "Locate the op CLI")
	pin = cmp.Or(strings.TrimSpace(strArg(s.c, "binary_path")), pin)
	s.binary = resolveSecretBinary(true, pin)
	if s.binary == "" {
		if pin != "" {
			s.print("  [red]✗ " + consoleSafe(pin) + " is not an executable op binary.[/red]")
		} else {
			s.print("  [red]✗ op not found on PATH.[/red]")
		}
		s.print("  Install the 1Password CLI: " + opDocs)
		return 1
	}
	s.print("  [green]✓[/green] " + consoleSafe(s.binary) + "  (" + consoleSafe(s.version()) + ")")
	if pin != "" {
		s.section.Set("binary_path", pin)
	}
	if account := strings.TrimSpace(strArg(s.c, "account")); account != "" {
		s.account = account
		s.section.Set("account", account)
		s.print("  Account: [cyan]" + consoleSafe(account) + "[/cyan]")
	}
	egressStep(s.console, 2, "Authentication")
	s.tokenEnv = cmp.Or(strings.TrimSpace(strArg(s.c, "token_env")), s.tokenEnv)
	if !secretEnvAllowed(s.tokenEnv) {
		return s.fail("Invalid token env var.")
	}
	s.section.Set("service_account_token_env", s.tokenEnv)
	s.token = strings.TrimSpace(strArg(s.c, "token"))
	if s.token != "" {
		s.print("  Verifying service-account token with `op whoami`…")
		who, err := s.identity()
		if err != nil {
			return s.fail("  ✗ op did not accept the token — nothing was changed.")
		}
		s.print("  [green]✓[/green] token accepted (" + consoleSafe(who) + ")")
		if !s.storeToken() {
			return 1
		}
		s.print("  [green]✓[/green] service-account token stored in " + consoleSafe(home.EnvPath()) + " as " + s.tokenEnv)
	} else if sendEnv(s.tokenEnv) != "" {
		s.print("  [green]✓[/green] using service-account token from " + s.tokenEnv)
	} else if who, err := s.identity(); err == nil {
		s.print("  [green]✓[/green] using existing op session (" + consoleSafe(who) + ")")
	} else {
		s.print("  [yellow]No service-account token and no active op session detected.[/yellow]\n  Either run [cyan]op signin[/cyan] (desktop/interactive) or set a service-account token in " + s.tokenEnv + ", then re-run status.")
	}
	s.section.Set("enabled", true)
	secretSection(s.section, "env")
	if !s.save() {
		return 1
	}
	s.blank()
	s.print("[green]✓ 1Password secret source is enabled.[/green]")
	s.print("  Map credentials:  [cyan]hermes secrets onepassword set OPENAI_API_KEY \"op://Private/OpenAI/api key\"[/cyan]\n  Preview:          [cyan]hermes secrets onepassword sync[/cyan]\n  Status:           [cyan]hermes secrets onepassword status[/cyan]")
	return 0
}

func (s *secretSource) pickProject() string {
	egressStep(s.console, 4, "Pick a project")
	projects, err := s.projects()
	if err != nil {
		s.fail("Could not list projects.")
		return ""
	}
	if len(projects) == 0 {
		s.print("  [yellow]No projects visible to this machine account.[/yellow]\n  In the Bitwarden web app, open the machine account → Projects tab and grant it access to at least one project.")
		return ""
	}
	table := rich.Table{Columns: []rich.Column{{Header: "#", Style: "cyan", Width: 4}, {Header: "Name"}, {Header: "ID", Style: "dim"}}}
	for i, p := range projects {
		table.Rows = append(table.Rows, []string{strconv.Itoa(i + 1), consoleSafe(p.Name), consoleSafe(p.ID)})
	}
	fmt.Fprint(s.w, table.Render(rich.Width()))
	for {
		line, ok := authInput(s.c, fmt.Sprintf("  Select project [1-%d]: ", len(projects)))
		if !ok {
			return ""
		}
		if i, err := strconv.Atoi(line); err == nil && i >= 1 && i <= len(projects) {
			return projects[i-1].ID
		}
		s.print("  [yellow]Invalid selection.[/yellow]")
	}
}

func (s *secretSource) pickRegion() bool {
	if s.server != "" && validSecretServer(s.server) {
		s.print("  Existing config: [cyan]" + consoleSafe(s.server) + "[/cyan]. Press Enter to keep, or pick a different option below.")
	} else {
		s.server = ""
	}
	s.print("  1. US Cloud  (https://vault.bitwarden.com — bws default)\n  2. EU Cloud  (https://vault.bitwarden.eu)\n  3. Self-hosted")
	for {
		choice, ok := authInput(s.c, "  Select region [1-3]: ")
		if !ok {
			return false
		}
		switch choice {
		case "":
			return true
		case "1":
			s.server = ""
			return true
		case "2":
			s.server = "https://vault.bitwarden.eu"
			return true
		case "3":
			s.server, ok = authInput(s.c, "  Server URL: ")
			return ok && s.server != ""
		default:
			s.print("  [yellow]Invalid selection.[/yellow]")
		}
	}
}

func (s *secretSource) setupBW() int {
	fmt.Fprint(s.w, panelFit([]string{"[bold]Bitwarden Secrets Manager setup[/bold]", "", "Need an access token? In the Bitwarden web app:", "  Secrets Manager → Machine accounts → [your account] →", "  Access tokens → Create access token", "", "Copy the token (starts with [cyan]0.[/cyan]…) — it cannot be retrieved later."}, "cyan"))
	s.token = strings.TrimSpace(strArg(s.c, "access_token"))
	server := cmp.Or(strings.TrimSpace(strArg(s.c, "server_url")), sendEnv("BWS_SERVER_URL"))
	project := strings.TrimSpace(strArg(s.c, "project_id"))
	if !stdinIsTerminal(s.c.Stdin) {
		var missing []string
		if s.token == "" {
			missing = append(missing, "--access-token")
		}
		if server == "" {
			missing = append(missing, "--server-url")
		}
		if project == "" {
			missing = append(missing, "--project-id")
		}
		if len(missing) > 0 {
			s.print("  [red]Non-interactive mode (no TTY) requires all setup flags.[/red]\n  Missing: " + strings.Join(missing, ", ") + "\n\n  Usage:\n    hermes secrets bitwarden setup \\\n      --access-token '0.xxx' \\\n      --server-url 'https://vault.bitwarden.com' \\\n      --project-id 'xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx'")
			return 1
		}
	}
	if !validSecretServer(server) {
		return s.fail("  ✗ Invalid Bitwarden server URL.")
	}
	if project != "" && !secretProjectID.MatchString(project) {
		return s.fail("  ✗ project_id must be a Bitwarden project UUID.")
	}
	if !secretEnvAllowed(s.tokenEnv) {
		return s.fail("Invalid token env var.")
	}
	egressStep(s.console, 1, "Install the bws CLI")
	if s.binary == "" {
		s.print("  No bws on PATH — downloading…")
		path, err := installBWS()
		if err != nil {
			s.print("  [red]✗ Could not install bws: " + consoleSafe(err.Error()) + "[/red]")
			s.print("  Manual install: https://github.com/bitwarden/sdk-sm/releases")
			return 1
		}
		s.binary = path
	}
	s.print("  [green]✓[/green] " + consoleSafe(s.binary) + "  (" + consoleSafe(s.version()) + ")")
	egressStep(s.console, 2, "Provide your access token")
	if s.token == "" {
		s.token, _ = whatsappInput(s.c, "  Paste access token ("+s.tokenEnv+")", true)
	}
	if s.token == "" {
		return s.fail("  Empty token, aborting.")
	}
	if !strings.HasPrefix(s.token, "0.") {
		s.print("  [yellow]Warning: token doesn't start with '0.' — usually that means you pasted something other than a BSM access token.  Continuing anyway.[/yellow]")
	}
	egressStep(s.console, 3, "Pick a Bitwarden region")
	if server != "" {
		s.server = server
	} else if !s.pickRegion() || !validSecretServer(s.server) {
		return s.fail("  ✗ Invalid Bitwarden server URL.")
	}
	s.print("  [green]✓[/green] using " + cmp.Or(consoleSafe(s.server), "bws default (US Cloud, https://vault.bitwarden.com)"))
	step := 4
	if project == "" {
		project = s.pickProject()
		if project == "" {
			return 1
		}
		step++
	}
	egressStep(s.console, step, "Test fetch")
	values, warnings, err := s.projectValues(project)
	if err != nil {
		return s.fail("  ✗ Fetch failed: " + consoleSafe(err.Error()))
	}
	if len(values) == 0 {
		s.print("  [yellow]Fetch succeeded but the project has no secrets.[/yellow]")
	} else {
		table := secretTable("Name", "Status")
		for _, name := range secretKeys(values) {
			status := "[green]new[/green]"
			switch s.skip(name) {
			case "bootstrap token":
				status = "[dim]bootstrap token — never overrides itself[/dim]"
			case "already set":
				status = "[yellow]already set in env (will be kept)[/yellow]"
			case "launch-only":
				status = "[dim]skip (launch-only)[/dim]"
			default:
				if sendEnv(name) != "" {
					status = "[yellow]already set in env (will be overwritten)[/yellow]"
				}
			}
			table.Rows = append(table.Rows, []string{name, status})
		}
		fmt.Fprint(s.w, table.Render(rich.Width()))
	}
	for _, msg := range warnings {
		s.print("  [yellow]warning:[/yellow] " + consoleSafe(msg))
	}
	if !s.storeToken() {
		return 1
	}
	s.print("  [green]✓[/green] access token stored in " + consoleSafe(home.EnvPath()) + " as " + s.tokenEnv)
	s.section.Set("enabled", true)
	s.section.Set("project_id", project)
	s.section.Set("server_url", s.server)
	s.section.Set("access_token_env", s.tokenEnv)
	if !s.save() {
		return 1
	}
	s.blank()
	s.print("[green]✓ Bitwarden Secrets Manager is enabled.[/green]")
	s.print("  Status:  [cyan]hermes secrets bitwarden status[/cyan]\n  Refresh: [cyan]hermes secrets bitwarden sync[/cyan]\n  Disable: [cyan]hermes secrets bitwarden disable[/cyan]")
	return 0
}
