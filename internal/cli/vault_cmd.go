package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/rich"
	"github.com/syntrofic/hermes-agent-go/internal/vault"
	"golang.org/x/term"
)

func init() {
	Register("vault", cmdVaultList)
	Register("vault list", cmdVaultList)
	Register("vault add", cmdVaultAdd)
	Register("vault sources", cmdVaultSources)
	Register("vault key", cmdVaultKey)
	Register("vault key migrate", cmdVaultKey)
	Register("vault rm", func(c *Ctx) int {
		id := strArg(c, "handle")
		ok, err := vault.GetStore().RemoveItem(id)
		if err != nil {
			return vaultError(c, err)
		}
		if ok {
			console{c.Stdout}.print("[green]Removed[/] " + consoleSafe(id))
		} else {
			console{c.Stdout}.print("[red]No vault item with handle '" + consoleSafe(id) + "'[/]")
		}
		return 0
	})
}

func vaultError(c *Ctx, err error) int {
	console{c.Stdout}.print("[red]Error:[/] " + consoleSafe(err.Error()))
	return 0
}

func cmdVaultList(c *Ctx) int {
	con := console{c.Stdout}
	items, err := vault.GetStore().ListItems()
	if err != nil {
		return vaultError(c, err)
	}
	var locked []string
	for _, row := range vault.Sources() {
		if row.Enabled && row.NeedsUnlock && !row.Unlocked {
			locked = append(locked, row.DisplayName)
		}
	}
	if len(items) == 0 && len(locked) == 0 {
		con.print("[dim]Vault is empty. Add an item with `hermes vault add`.[/]")
		return 0
	}
	if len(items) > 0 {
		table := rich.Table{Title: fmt.Sprintf("Vault items (%d)", len(items))}
		for _, col := range []string{"Handle", "Source", "Kind", "Label", "Identifier", "Origin"} {
			style := ""
			if col == "Handle" {
				style = "bold"
			}
			table.Columns = append(table.Columns, rich.Column{Header: col, Style: style})
		}
		for _, item := range items {
			field := func(k string) string {
				v, _ := item[k].(string)
				if v == "" {
					return "-"
				}
				return consoleSafe(v)
			}
			table.Rows = append(table.Rows, []string{field("id"), "Hermes vault", field("kind"), field("label"), field("identifier"), field("origin")})
		}
		fmt.Fprint(c.Stdout, table.Render(rich.Width()))
		con.print("[dim]Passwords are never shown; the agent fills them server-side from the handle.[/]")
	}
	for _, name := range locked {
		con.print("[yellow]" + name + "[/] is enabled but locked — the agent will ask you to unlock it when it needs a login.")
	}
	return 0
}

func cmdVaultSources(c *Ctx) int {
	con := console{c.Stdout}
	name := strArg(c, "enable")
	on := name != ""
	if !on {
		name = strArg(c, "disable")
	}
	if name != "" {
		if !vault.KnownExternal(name) {
			con.print("[red]Unknown password manager '" + consoleSafe(name) + "'[/] (expected one of onepassword, bitwarden)")
			return 0
		}
		if err := vault.SetSourceEnabled(name, on); err != nil {
			return vaultError(c, err)
		}
		label := "off"
		if on {
			label = "on"
		} else {
			vault.Lock(name)
		}
		for _, row := range vault.Sources() {
			if row.Name == name {
				con.print("[green]" + row.DisplayName + " " + label + "[/] for browser logins.")
			}
		}
		return 0
	}
	for _, row := range vault.Sources() {
		if row.Name == "local" {
			continue
		}
		status := "[dim]not installed[/]"
		if row.Enabled {
			status = "[green]detected[/] · the agent asks you to unlock it when it needs a login"
		} else if row.Installed {
			status = "[dim]turned off[/] (`hermes vault sources --enable " + row.Name + "` to use it)"
		}
		con.print(fmt.Sprintf("  %-10s %s", row.DisplayName, status))
	}
	con.print("[dim]Managers are picked up automatically when their CLI is installed and signed in.[/]")
	return 0
}

func cmdVaultKey(c *Ctx) int {
	con := console{c.Stdout}
	store := vault.GetStore()
	target := strArg(c, "to")
	if target != "" {
		if err := store.MigrateKey(target); err != nil {
			return vaultError(c, err)
		}
		if err := config.WriteConfigKeys(home.ConfigPath(), config.KV{Key: "vault.key_storage", Value: target}); err != nil {
			return vaultError(c, err)
		}
	}
	loc, err := store.Location()
	if err != nil {
		return vaultError(c, err)
	}
	if target != "" {
		switch {
		case loc.Storage == "none":
			where := "vault.key"
			if target == "keychain" {
				where = "the OS keychain"
			}
			con.print("No vault key exists yet. The first saved item creates one in " + where + " (vault.key_storage = " + target + ").")
		case target == "keychain":
			con.print("[green]Vault key moved to the OS keychain[/] (" + vault.KeychainLabel() + "); vault.key was removed after the keychain copy decrypted the vault.")
			con.print("[dim]Backups of this profile now hold the encrypted vault without its key; `hermes vault key migrate --to file` before moving the profile to another machine.[/]")
		default:
			con.print("[green]Vault key moved to[/] " + consoleSafe(loc.Path) + " (0600).")
			if loc.Account != "" {
				con.print("[yellow]The keychain copy (" + loc.Account + ") could not be removed yet;[/] run this command again when the keychain is reachable.")
			} else {
				con.print("Keychain entry removed.")
			}
		}
		return 0
	}
	switch loc.Storage {
	case "keychain":
		con.print("[bold]Vault key: OS keychain[/] service '" + loc.Service + "', account '" + loc.Account + "'")
	case "file":
		con.print("Vault key: [bold]file[/] " + consoleSafe(loc.Path) + " (0600, beside the encrypted vault)")
	default:
		con.print("Vault key: [dim]none yet[/] (created with the first saved item)")
	}
	con.print("New vaults use: vault.key_storage = " + consoleSafe(vault.KeyStorage()))
	con.print("OS keychain here: " + vault.KeychainLabel())
	return 0
}

func cmdVaultAdd(c *Ctx) int {
	con := console{c.Stdout}
	con.print("[bold]Add a vault item[/] (the password is encrypted at rest and the agent never sees it; the identifier is visible metadata the agent can type itself)")
	in := bufio.NewReader(c.Stdin)
	var readErr error
	ask := func(prompt string, hidden, required bool) string {
		for readErr == nil {
			fmt.Fprint(c.Stdout, prompt)
			var v string
			if f, ok := c.Stdin.(*os.File); ok && hidden && term.IsTerminal(int(f.Fd())) {
				b, e := term.ReadPassword(int(f.Fd()))
				fmt.Fprintln(c.Stdout)
				v, readErr = string(b), e
				clear(b)
			} else {
				v, readErr = in.ReadString('\n')
				if errors.Is(readErr, io.EOF) && v != "" {
					readErr = nil
				}
				v = strings.TrimSuffix(strings.TrimSuffix(v, "\n"), "\r")
			}
			if !hidden {
				v = strings.TrimSpace(v)
			}
			if !required || v != "" {
				return v
			}
		}
		return ""
	}
	kind := strArg(c, "kind")
	for kind == "" && readErr == nil {
		kind = strings.ToLower(ask("Kind (login/payment/address) [login]: ", false, false))
		if kind == "" {
			kind = "login"
		}
		if !slices.Contains([]string{"login", "payment", "address"}, kind) {
			con.print("[red]Unknown kind '" + consoleSafe(kind) + "'[/]")
			kind = ""
		}
	}
	label := ask("Label (e.g. 'GitHub work account'): ", false, true)
	var origin string
	values := map[string]any{}
	if kind == "login" {
		origin = ask("Site origin (e.g. https://github.com): ", false, true)
		name := ""
		for readErr == nil && !slices.Contains([]string{"email", "phone", "username"}, name) {
			name = strings.ToLower(ask("Identifier type (email/phone/username) [email]: ", false, false))
			if name == "" {
				name = "email"
			}
		}
		if readErr == nil {
			values["identifier_type"] = name
			values["identifier"] = ask(strings.ToUpper(name[:1])+name[1:]+": ", false, true)
			values["password"] = ask("Password (hidden): ", true, true)
			values["otp_secret"] = ask("Authenticator key (optional, hidden; the 2FA \"setup key\" or otpauth:// link — Enter to skip): ", true, false)
		}
	} else {
		origin = ask("Site origin the item may be filled on (e.g. https://shop.example.com): ", false, true)
		con.print("[dim]" + kind + " fields are filled only on that origin; card values are read hidden.[/]")
		fields := vault.AddressFields
		if kind == "payment" {
			fields = vault.PaymentFields
		}
		for _, field := range fields {
			required := slices.Contains(vault.Required[kind], field)
			prompt := strings.ReplaceAll(field, "_", " ")
			if !required {
				prompt += " (optional)"
			}
			if value := strings.TrimSpace(ask(prompt+": ", kind == "payment", required)); value != "" {
				values[field] = value
			}
		}
	}
	if readErr != nil {
		fmt.Fprintln(c.Stderr, "Vault input cancelled.")
		return 1
	}
	meta, err := vault.GetStore().AddItem(kind, label, origin, values)
	if err != nil {
		return vaultError(c, err)
	}
	con.print(fmt.Sprintf("[green]Stored.[/] handle=[bold]%s[/] kind=%s origin=%s", meta["id"], kind, consoleSafe(fmt.Sprint(meta["origin"]))))
	return 0
}
