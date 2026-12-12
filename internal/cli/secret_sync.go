package cli

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/rich"
)

func secretKeys(values map[string]string) []string {
	return slices.Sorted(maps.Keys(values))
}

func secretEnvAllowed(name string) bool {
	switch strings.ToUpper(name) {
	case "HOME", "TMPDIR", "USER", "BWS_SERVER_URL", "OP_ACCOUNT", "OP_CONFIG_DIR", "OP_CONNECT_HOST", "OP_BIOMETRIC_UNLOCK_ENABLED":
		return false
	}
	return config.ValidateEnvName(name) == nil && config.ValidateEnvName(strings.ToUpper(name)) == nil
}

// Check before a reference read. A protected, already-set key must not invoke
// op at all, even during a dry run.
func (s *secretSource) skip(name string) string {
	secrets := subMap(s.cfg, "secrets")
	if name == s.tokenEnv || name == opTokenEnv || name == bwsTokenEnv || name == mstr(subMap(secrets, "onepassword"), "service_account_token_env", opTokenEnv) || name == mstr(subMap(secrets, "bitwarden"), "access_token_env", bwsTokenEnv) {
		if s.onepassword {
			return "token var"
		}
		return "bootstrap token"
	}
	if !secretEnvAllowed(name) {
		return "launch-only"
	}
	if sendEnv(name) != "" {
		if !mbool(s.section, "override_existing", true) {
			return "already set"
		}
		raw, _ := mget(secrets, "preserve_existing")
		preserve, _ := raw.([]any)
		for _, v := range preserve {
			if key, ok := v.(string); ok && name == strings.TrimSpace(key) {
				return "already set"
			}
		}
	}
	return ""
}

func (s *secretSource) sync(apply bool) int {
	name := "Bitwarden"
	if s.onepassword {
		name = "1Password"
	}
	if !s.enabled {
		s.print("[yellow]" + name + " integration is disabled.  Run `hermes secrets " + s.name + " setup` first.[/yellow]")
		return 1
	}
	var keys, warnings []string
	data := map[string]string{}
	header := "Name"
	if s.onepassword {
		header = "Env var"
		refs := subMap(s.section, "env")
		if refs == nil || len(refs.Keys) == 0 {
			s.print("[yellow]No op:// references configured.  Add one with `hermes secrets onepassword set ENV_VAR \"op://…\"`.[/yellow]")
			return 0
		}
		keys = slices.Sorted(slices.Values(refs.Keys))
		for _, key := range keys {
			ref := strings.TrimSpace(mstr(refs, key, ""))
			if !dotenv.NameRE.MatchString(key) || !validOPReference(ref) {
				warnings = append(warnings, "Skipping an invalid reference mapping.")
				continue
			}
			if s.skip(key) != "" {
				continue
			}
			if s.binary == "" {
				return s.fail("op CLI not found.  Install the 1Password CLI (" + opDocs + ") or set secrets.onepassword.binary_path to its absolute location.")
			}
			value, err := s.readReference(ref)
			if err != nil {
				warnings = append(warnings, "Could not resolve "+key+".")
				continue
			}
			data[key] = value
		}
	} else {
		if s.token == "" {
			return s.fail(consoleSafe(s.tokenEnv) + " is not set.")
		}
		id := strings.TrimSpace(mstr(s.section, "project_id", ""))
		if id == "" {
			return s.fail("No project_id configured.")
		}
		var err error
		if s.binary == "" && mbool(s.section, "auto_install", true) && secretProjectID.MatchString(id) && validSecretServer(s.server) {
			s.binary, err = installBWS()
			if err != nil {
				return s.fail("Could not install bws.")
			}
		}
		data, warnings, err = s.projectValues(id)
		if err != nil {
			return s.fail("Fetch failed: " + consoleSafe(err.Error()))
		}
		if len(data) == 0 {
			s.print("[yellow]No secrets in project.[/yellow]")
			return 0
		}
		keys = secretKeys(data)
	}
	table := secretTable(header, "Action")
	applied := 0
	var skipped [][]string
	for _, key := range keys {
		reason := s.skip(key)
		value, found := data[key]
		action := ""
		switch {
		case reason != "":
			if s.onepassword && apply {
				skipped = append(skipped, []string{consoleSafe(key), "[dim]skipped (already set / token var)[/dim]"})
				continue
			}
			action = "[dim]skip (" + reason + ")[/dim]"
		case !found:
			if apply {
				continue
			}
			action = "[red]unresolved (see warnings)[/red]"
		case apply:
			already := sendEnv(key) != ""
			if os.Setenv(key, value) != nil {
				return s.fail("Could not set " + consoleSafe(key) + ".")
			}
			action = "[green]exported[/green]"
			if already && !s.onepassword {
				action += " (overrode)"
			}
			applied++
		default:
			action = "[green]would export[/green]"
			if sendEnv(key) != "" {
				action += " (overrides)"
			}
		}
		table.Rows = append(table.Rows, []string{consoleSafe(key), action})
	}
	table.Rows = append(table.Rows, skipped...)
	fmt.Fprint(s.w, table.Render(rich.Width()))
	for _, msg := range warnings {
		s.print("[yellow]warning:[/yellow] " + consoleSafe(msg))
	}
	if apply {
		s.print(fmt.Sprintf("\n  [green]Exported %d secret(s) into current process.[/green]", applied))
	} else {
		s.print("\n  This was a dry-run.  Re-run with [cyan]--apply[/cyan] to export into the current process.")
	}
	return 0
}
