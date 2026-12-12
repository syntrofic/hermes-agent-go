package cli

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/egress"
	"github.com/syntrofic/hermes-agent-go/internal/gatewayattach"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/rich"
)

const (
	opDocs      = "https://developer.1password.com/docs/cli/get-started/"
	opTokenEnv  = "OP_SERVICE_ACCOUNT_TOKEN"
	bwsTokenEnv = "BWS_ACCESS_TOKEN"
)

func init() {
	for _, path := range []string{
		"secrets", "secrets bitwarden", "secrets bitwarden disable", "secrets bitwarden install",
		"secrets bitwarden setup", "secrets bitwarden status", "secrets bitwarden sync", "secrets bitwarden token",
		"secrets onepassword", "secrets onepassword disable", "secrets onepassword remove",
		"secrets onepassword set", "secrets onepassword setup", "secrets onepassword status",
		"secrets onepassword sync", "secrets onepassword token",
	} {
		Register(path, cmdSecretSource)
	}
	// Only a proxy explicitly configured for Bitwarden uses this hook.
	missing := egress.FetchBitwardenSecrets
	egress.FetchBitwardenSecrets = func(token, project string) (map[string]string, []string, error) {
		client := secretClient{binary: resolveSecretBinary(false, ""), token: token}
		if client.binary == "" {
			return missing(token, project)
		}
		cfg, err := config.LoadForSave(home.ConfigPath())
		if err != nil {
			return nil, nil, fmt.Errorf("could not read Bitwarden configuration")
		}
		client.server = secretServer(subMap(subMap(cfg, "secrets"), "bitwarden"))
		return client.projectValues(project)
	}
}

func secretServer(bw *pyval.Map) string {
	return cmp.Or(strings.TrimSpace(mstr(bw, "server_url", "")), sendEnv("BWS_SERVER_URL"))
}

type secretSource struct {
	console
	c              *Ctx
	cfg, section   *pyval.Map
	name, tokenEnv string
	enabled        bool
	secretClient
}

func secretSection(m *pyval.Map, key string) *pyval.Map {
	if section := subMap(m, key); section != nil {
		return section
	}
	section := pyval.NewMap()
	m.Set(key, section)
	return section
}

func cmdSecretSource(c *Ctx) int {
	s := &secretSource{c: c, console: console{c.Stdout}}
	action := strArg(c, "secrets_bw_command")
	switch strArg(c, "secrets_command") {
	case "bitwarden", "bw":
		s.name = "bitwarden"
	case "onepassword", "op", "1password":
		s.name = "onepassword"
		s.onepassword = true
		action = strArg(c, "secrets_op_command")
	default:
		return platformHelp(c, 0, "secrets")
	}
	if action == "" {
		return platformHelp(c, 1, "secrets", s.name)
	}
	if gatewayattach.RunElsewhereVerdict(home.Dir()) != nil {
		fmt.Fprintln(c.Stderr, "hermes secrets: this profile runs on another backend. Configure secrets on that backend instead.")
		return 1
	}
	cfg, err := config.LoadForSave(home.ConfigPath())
	if err != nil {
		return s.fail("Could not load config.yaml.")
	}
	s.cfg = cfg
	secrets := secretSection(cfg, "secrets")
	op, bw := subMap(secrets, "onepassword"), subMap(secrets, "bitwarden")
	opEnv := cmp.Or(strings.TrimSpace(mstr(op, "service_account_token_env", "")), opTokenEnv)
	bwEnv := cmp.Or(strings.TrimSpace(mstr(bw, "access_token_env", "")), bwsTokenEnv)
	if mbool(op, "enabled", false) && (subMap(op, "env") == nil || len(subMap(op, "env").Keys) == 0) {
		fmt.Fprintln(c.Stderr, "  1Password: secrets.onepassword.enabled is true but the env: map is empty.  Add ENV_VAR: op://vault/item/field entries.\n  1Password: → Run `hermes secrets onepassword setup` to finish configuration.")
	}
	if mbool(bw, "enabled", false) && config.ValidateEnvName(bwEnv) == nil && sendEnv(bwEnv) == "" {
		fmt.Fprintf(c.Stderr, "  Bitwarden Secrets Manager: secrets.bitwarden.enabled is true but %s is not set.  Run `hermes secrets bitwarden setup`.\n  Bitwarden Secrets Manager: → Run `hermes secrets bitwarden setup` to finish configuration.\n", bwEnv)
	}
	s.section = secretSection(secrets, s.name)
	s.enabled = mbool(s.section, "enabled", false)
	s.tokenEnv = bwEnv
	pin := ""
	if s.onepassword {
		s.tokenEnv = opEnv
		pin = strings.TrimSpace(mstr(op, "binary_path", ""))
		s.account = strings.TrimSpace(mstr(op, "account", ""))
	} else {
		s.server = secretServer(bw)
	}
	if secretEnvAllowed(s.tokenEnv) {
		s.token = sendEnv(s.tokenEnv)
	}
	s.binary = resolveSecretBinary(s.onepassword, pin)
	switch action {
	case "disable":
		s.section.Set("enabled", false)
		if !s.save() {
			return 1
		}
		if s.onepassword {
			s.print("[green]Disabled.[/green]  1Password references will NOT be resolved on the next Hermes invocation.\n  Your reference mappings are left in config.yaml — remove them with [cyan]hermes secrets onepassword remove ENV_VAR[/cyan] if you no longer need them.")
		} else {
			s.print("[green]Disabled.[/green]  Bitwarden secrets will NOT be pulled on the next Hermes invocation.\n  Your access token is left in .env — remove it manually if you also want to revoke the credential.")
		}
		return 0
	case "set", "remove":
		return s.reference(action)
	case "status":
		return s.status()
	case "sync":
		return s.sync(boolArg(c, "apply"))
	case "token":
		return s.rotate()
	case "setup":
		if s.onepassword {
			return s.setupOP(pin)
		}
		return s.setupBW()
	case "install":
		path, err := installBWS()
		if err != nil {
			return s.fail("Install failed: " + consoleSafe(err.Error()))
		}
		s.binary = path
		s.print("[green]✓[/green] " + consoleSafe(path) + "  (" + consoleSafe(s.version()) + ")")
		return 0
	}
	return 1
}

func (s *secretSource) fail(msg string) int {
	s.print("[red]" + msg + "[/red]")
	return 1
}
func (s *secretSource) save() bool {
	if config.SaveConfig(home.ConfigPath(), s.cfg) != nil {
		s.fail("Could not write config.yaml.")
		return false
	}
	return true
}

func validOPReference(value string) bool {
	return strings.HasPrefix(value, "op://") && !strings.ContainsAny(value, "\x00\r\n")
}

func (s *secretSource) reference(action string) int {
	key := strArg(s.c, "env_var")
	refs := secretSection(s.section, "env")
	if action == "remove" {
		if _, ok := refs.Get(key); !ok {
			s.print("[yellow]" + consoleSafe(key) + " is not mapped.[/yellow]")
			return 1
		}
		refs.Delete(key)
		if !s.save() {
			return 1
		}
		s.print("[green]✓[/green] removed mapping for [cyan]" + consoleSafe(key) + "[/cyan]")
		return 0
	}
	ref := strings.TrimSpace(strArg(s.c, "reference"))
	if !dotenv.NameRE.MatchString(key) {
		return s.fail("Skipping " + consoleSafe(pyval.Repr(key)) + ": not a valid env-var name")
	}
	if !validOPReference(ref) {
		reason := "value is not an op:// secret reference"
		if ref == "" {
			reason = consoleSafe(pyval.Repr(ref)) + " is not an op:// secret reference"
		}
		return s.fail("Skipping " + consoleSafe(pyval.Repr(key)) + ": " + reason)
	}
	refs.Set(key, ref)
	if !s.save() {
		return 1
	}
	s.print("[green]✓[/green] mapped [cyan]" + key + "[/cyan] → " + consoleSafe(ref))
	if !s.enabled {
		s.print("  [yellow]Note: the integration is disabled — run [cyan]hermes secrets onepassword setup[/cyan] to turn it on.[/yellow]")
	}
	return 0
}

func (s *secretSource) status() int {
	rows := []statusRow{{"Enabled", egressYN(s.enabled)}}
	if s.onepassword {
		rows = append(rows, statusRow{"Account", cmp.Or(consoleSafe(s.account), "[dim]default[/dim]")})
	}
	rows = append(rows, statusRow{"Token env var", consoleSafe(s.tokenEnv)}, statusRow{"Token in env", egressYN(s.token != "")})
	title := "Bitwarden Secrets Manager"
	project := strings.TrimSpace(mstr(s.section, "project_id", ""))
	if !s.onepassword {
		validation := "[green]passed[/green]"
		switch {
		case !s.enabled:
			validation = "[dim]not checked[/dim] (integration disabled)"
		case s.token == "":
			validation = "[dim]not checked[/dim] (token missing)"
		case s.binary == "":
			validation = "[dim]not checked[/dim] (bws not installed)"
		default:
			if _, err := s.projects(); err != nil {
				validation = "[red]failed[/red]"
			}
		}
		server := ""
		if s.server != "" {
			if !validSecretServer(s.server) {
				server = "invalid endpoint"
			} else {
				server = consoleSafe(s.server)
			}
		}
		rows = append(rows, statusRow{"Token validation", validation}, statusRow{"Project ID", cmp.Or(consoleSafe(project), "[dim](unset)[/dim]")}, statusRow{"Server URL", cmp.Or(server, "[dim]default (US Cloud, https://vault.bitwarden.com)[/dim]")})
	}
	rows = append(rows, statusRow{"Override existing", egressYN(mbool(s.section, "override_existing", true))}, statusRow{"Cache TTL (s)", mstr(s.section, "cache_ttl_seconds", "300")})
	binary := ""
	if s.binary != "" {
		binary = consoleSafe(s.binary) + " (" + consoleSafe(s.version()) + ")"
	}
	refs := subMap(s.section, "env")
	var names []string
	if refs != nil {
		names = slices.Sorted(slices.Values(refs.Keys))
	}
	if s.onepassword {
		title = "1Password secret source"
		rows = append(rows, statusRow{"op binary", cmp.Or(binary, "[yellow]not found[/yellow]")}, statusRow{"References", fmt.Sprint(len(names))})
	} else {
		rows = append(rows, statusRow{"Auto-install", egressYN(mbool(s.section, "auto_install", true))}, statusRow{"bws binary", cmp.Or(binary, "[yellow]not installed[/yellow]")})
	}
	fmt.Fprint(s.w, rich.Panel(strings.TrimSuffix(renderGridTable(rows), "\n"), title, "", rich.Width()))
	if s.onepassword && len(names) > 0 {
		t := secretTable("Env var", "Reference")
		for _, name := range names {
			ref := mstr(refs, name, "")
			if !validOPReference(ref) {
				ref = "(invalid reference)"
			}
			t.Rows = append(t.Rows, []string{consoleSafe(name), consoleSafe(ref)})
		}
		fmt.Fprint(s.w, t.Render(rich.Width()))
	}
	if !s.enabled {
		s.print("\n  Run [cyan]hermes secrets " + s.name + " setup[/cyan] to enable.")
		return 0
	}
	if s.onepassword {
		if s.binary != "" && s.token == "" {
			if identity, err := s.identity(); err == nil {
				s.print("\n  [green]Active op session:[/green] " + consoleSafe(identity))
			} else {
				s.print("\n  [yellow]No active op session and " + consoleSafe(s.tokenEnv) + " is unset — Hermes will warn and skip 1Password on next startup.[/yellow]")
			}
		}
		if len(names) == 0 {
			s.print("\n  [yellow]No references mapped yet.[/yellow]  Add one: [cyan]hermes secrets onepassword set ENV_VAR \"op://…\"[/cyan]")
		}
	} else {
		if s.token == "" {
			s.print("\n  [yellow]Enabled but " + consoleSafe(s.tokenEnv) + " is not set — Hermes will skip BSM and warn on next startup.[/yellow]")
		}
		if project == "" {
			s.print("\n  [yellow]Enabled but no project_id — nothing to fetch.[/yellow]")
		}
	}
	return 0
}

func secretTable(one, two string) rich.Table {
	return rich.Table{Columns: []rich.Column{{Header: one, Style: "cyan"}, {Header: two}}}
}
