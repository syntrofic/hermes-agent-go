package cli

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func init() {
	Register("auth", cmdAuthMenu)
	Register("auth add", cmdAuthAdd)
	Register("auth refresh", cmdAuthRefresh)
	Register("auth logout", cmdAuthLogout)
	Register("auth disconnect", cmdAuthDisconnect)
}

func cmdAuthMenu(c *Ctx) int {
	fmt.Fprintln(c.Stdout, "Credential Pool Status")
	fmt.Fprintln(c.Stdout, strings.Repeat("=", 50))
	if rc := cmdAuthList(c); rc != 0 {
		return rc
	}
	fmt.Fprintln(c.Stdout, "\nWhat would you like to do?")
	items := []string{"Add a credential", "Remove a credential", "Reset cooldowns for a provider", "Set rotation strategy for a provider", "Exit"}
	for i, title := range items {
		fmt.Fprintf(c.Stdout, "  %d. %s\n", i+1, title)
	}
	answer, _ := authInput(c, "\nChoice: ")
	prompt := map[string]string{"1": "add credential for", "2": "remove credential from", "3": "reset cooldowns for", "4": "set strategy for"}[answer]
	if prompt == "" {
		return 0
	}
	fmt.Fprintln(c.Stdout, "\nKnown providers: "+strings.Join(authCatalog.Listed, ", "))
	if cfg, err := config.LoadUser(home.ConfigPath()); err == nil {
		var labels []string
		if defs, ok := cfg.M["custom_providers"].([]any); ok {
			for _, v := range defs {
				if m, ok := v.(*pyval.Map); ok && authString(m, "name") != "" {
					labels = append(labels, authString(m, "name"))
				}
			}
		}
		if len(labels) > 0 {
			fmt.Fprintln(c.Stdout, "Custom endpoints: "+strings.Join(labels, ", "))
		}
	}
	raw, ok := authInput(c, "Provider to "+prompt+": ")
	if !ok || raw == "" {
		return 0
	}
	name := authProviderName(raw)
	c.Args["provider"] = name
	switch answer {
	case "1":
		if _, err := authEndpoint(name); err != nil {
			return authFailure(c, err)
		}
		c.Args["auth_type"] = "api_key"
		if authSupportsOAuth(name) {
			fmt.Fprintf(c.Stdout, "\n%s supports both API keys and OAuth login.\n  1. API key (paste a key from the provider dashboard)\n  2. OAuth login (authenticate via browser)\n", name)
			kind, ok := authInput(c, "Type [1/2]: ")
			if !ok {
				return 0
			}
			if kind == "2" {
				c.Args["auth_type"] = "oauth"
			}
		}
		label, ok := authInput(c, "Label / account name (optional): ")
		if !ok {
			return 0
		}
		c.Args["label"] = label
		return cmdAuthAdd(c)
	case "2":
		pool, err := oauth.DefaultStore().ReadCredentialPool()
		if err != nil {
			return authFailure(c, err)
		}
		name = authPoolName(pool, raw)
		c.Args["provider"] = name
		rows, err := authRows(pool, name)
		if err != nil {
			return authFailure(c, err)
		}
		if len(rows) == 0 {
			fmt.Fprintf(c.Stdout, "No credentials for %s.\n", name)
			return 0
		}
		for i, row := range rows {
			line := fmt.Sprintf("  #%d  %-25s %-10s %s%s [id:%s]", i+1, authLabel(row), authString(row, "auth_type"), authString(row, "source"), authCooldown(row, time.Now()), authString(row, "id"))
			fmt.Fprintln(c.Stdout, authPublic(row, line))
		}
		target, _ := authInput(c, "Remove #, id, or label (blank to cancel): ")
		if target == "" {
			return 0
		}
		c.Args["target"] = target
		return cmdAuthRemove(c)
	case "3":
		c.Args["provider"] = raw
		return cmdAuthReset(c)
	case "4":
		return authSetStrategy(c, name)
	}
	return 0
}

func authSetStrategy(c *Ctx, name string) int {
	cfg, err := config.LoadForSave(home.ConfigPath())
	if err != nil {
		return authFailure(c, err)
	}
	strategies, _ := cfg.M["credential_pool_strategies"].(*pyval.Map)
	if strategies == nil {
		strategies = pyval.NewMap()
		cfg.Set("credential_pool_strategies", strategies)
	}
	current := authString(strategies, name)
	if current == "" {
		current = "fill_first"
	}
	choices := []string{"fill_first", "round_robin", "least_used", "random"}
	descriptions := []string{"Use first key until exhausted, then next", "Cycle through keys evenly", "Always pick the least-used key", "Random selection"}
	fmt.Fprintf(c.Stdout, "\nCurrent strategy for %s: %s\n\n", name, current)
	for i, strategy := range choices {
		arrow := ""
		if strategy == current {
			arrow = " ←"
		}
		fmt.Fprintf(c.Stdout, "  %d. %-15s — %s%s\n", i+1, strategy, descriptions[i], arrow)
	}
	value, _ := authInput(c, "\nStrategy [1-4]: ")
	if value == "" {
		return 0
	}
	i, err := strconv.Atoi(value)
	if err != nil || i < 1 || i > len(choices) {
		fmt.Fprintln(c.Stdout, "Invalid choice.")
		return 0
	}
	strategies.Set(name, choices[i-1])
	if err := config.SaveConfig(home.ConfigPath(), cfg); err != nil {
		return authFailure(c, err)
	}
	fmt.Fprintf(c.Stdout, "Set %s strategy to: %s\n", name, choices[i-1])
	return 0
}
