package cli

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/argparse"
	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/provider"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"golang.org/x/term"
)

func authInput(c *Ctx, question string) (string, bool) {
	fmt.Fprint(c.Stdout, question)
	if readerIsTTY(c.Stdin) {
		line, err := readPromptLine(c.Stdin)
		return strings.TrimSpace(line), err == nil
	}
	reader, ok := c.Stdin.(*bufio.Reader)
	if !ok {
		reader = bufio.NewReader(c.Stdin)
		c.Stdin = reader
	}
	line, err := reader.ReadString('\n')
	return strings.TrimSpace(line), err == nil || line != ""
}

func authSecret(c *Ctx) (string, error) {
	if value := strings.TrimSpace(strArg(c, "api_key")); value != "" {
		return value, nil
	}
	if file, ok := c.Stdin.(*os.File); ok && term.IsTerminal(int(file.Fd())) {
		fmt.Fprint(c.Stdout, "Paste your API key: ")
		data, err := term.ReadPassword(int(file.Fd()))
		fmt.Fprintln(c.Stdout)
		if err == nil && strings.TrimSpace(string(data)) != "" {
			return strings.TrimSpace(string(data)), nil
		}
	} else if value, _ := authInput(c, "Paste your API key: "); value != "" {
		return value, nil
	}
	return "", errors.New("No API key provided.")
}

func configuredAuthEndpoints(cfg *pyval.Map) map[string]*pyval.Map {
	result := map[string]*pyval.Map{}
	if cfg == nil {
		return result
	}
	if defs, ok := cfg.M["providers"].(*pyval.Map); ok {
		for _, key := range defs.Keys {
			if row, ok := defs.M[key].(*pyval.Map); ok {
				result[strings.ToLower(key)] = row
			}
		}
	}
	if entries, ok := cfg.M["custom_providers"].([]any); ok {
		for _, v := range entries {
			row, _ := v.(*pyval.Map)
			if name := strings.TrimSpace(authString(row, "name")); name != "" {
				result["custom:"+strings.ReplaceAll(strings.ToLower(name), " ", "-")] = row
			}
		}
	}
	return result
}

func authEndpoint(name string) (string, error) {
	cfg, err := config.LoadUser(home.ConfigPath())
	if err != nil {
		return "", err
	}
	endpoints := configuredAuthEndpoints(cfg)
	if row := endpoints[name]; row != nil {
		return strings.TrimSpace(authString(row, "base_url")), nil
	}
	if spec, ok := authCatalog.Providers[name]; ok {
		return spec.URL, nil
	}
	if strings.HasPrefix(name, "custom:") {
		return "", nil
	}
	choices := slices.Clone(authCatalog.Known)
	for _, row := range endpoints {
		choices = append(choices, authString(row, "name"))
	}
	slices.Sort(choices)
	choices = slices.Compact(choices)
	hint := ""
	if near := argparse.GetCloseMatches(name, choices, 3, .5); len(near) > 0 {
		hint = " Did you mean " + strings.Join(near, ", ") + "?"
	}
	return "", fmt.Errorf("Unknown provider '%s'.%s Run `hermes auth` to see the provider list, or `hermes model` to pick one interactively.", name, hint)
}

func authSupportsOAuth(name string) bool {
	switch name {
	case "openai-codex", "xai-oauth", "anthropic", "openrouter", "minimax-oauth", "qwen-oauth", "nous":
		return true
	}
	return false
}

func cmdAuthAdd(c *Ctx) int {
	name := authProviderName(strArg(c, "provider"))
	baseURL, err := authEndpoint(name)
	if err != nil {
		return authFailure(c, err)
	}
	mode := strArg(c, "auth_type")
	if mode == "" && authSupportsOAuth(name) && name != "openrouter" {
		mode = "oauth"
	}
	var row, state *pyval.Map
	if mode == "oauth" {
		if !authSupportsOAuth(name) {
			return authFailure(c, fmt.Errorf("`hermes auth add %s` is not implemented for auth type oauth yet.", name))
		}
		row, state, err = authOAuthLogin(c, name)
		if err != nil {
			return authFailure(c, err)
		}
	} else {
		token, err := authSecret(c)
		if err != nil {
			return authFailure(c, err)
		}
		row = pyval.NewMap()
		row.Set("access_token", token)
		row.Set("auth_type", "api_key")
		row.Set("source", "manual")
		row.Set("base_url", baseURL)
	}
	if name == "nous" && state != nil {
		return saveNousAccount(c, row, state, false)
	}
	return saveAuthEntry(c, name, row, mode == "oauth")
}

func saveAuthEntry(c *Ctx, name string, row *pyval.Map, oauthLogin bool) int {
	store := oauth.DefaultStore()
	if err := seedAuthEnv(store, name); err != nil {
		return authFailure(c, err)
	}
	var raw [3]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return authFailure(c, err)
	}
	row.Set("id", hex.EncodeToString(raw[:]))
	label := strings.TrimSpace(strArg(c, "label"))
	priority, move := intPtrArg(c, "priority")
	var total int
	err := store.Update(func(doc *pyval.Map) (bool, error) {
		pool := oauth.Section(doc, "credential_pool")
		rows, err := authRows(pool, name)
		if err != nil {
			return false, err
		}
		total = len(rows) + 1
		if label == "" {
			prefix := "api-key"
			if oauthLogin {
				prefix = name + "-oauth"
			}
			label = prefix + "-" + strconv.Itoa(total)
		}
		row.Set("label", label)
		slot := len(rows)
		if move {
			slot = max(0, min(*priority, len(rows)))
		}
		rows = slices.Insert(rows, slot, row)
		for i, item := range rows {
			item.Set("priority", int64(i))
		}
		orderAuthRows(rows, name)
		updated := make([]any, len(rows))
		for i, item := range rows {
			updated[i] = authPersistRow(item, name)
		}
		pool.Set(name, updated)
		if sup, ok := doc.M["suppressed_sources"].(*pyval.Map); ok {
			sup.Delete(name)
		}
		if oauthLogin && (name == "openai-codex" || name == "xai-oauth") && total == 1 && !pyTruthy(doc.M["active_provider"]) {
			doc.Set("active_provider", name)
		}
		return true, nil
	})
	if err != nil {
		return authFailure(c, err)
	}
	role := ""
	if oauthLogin {
		role = " OAuth"
	}
	fmt.Fprintf(c.Stdout, "Added %s%s credential #%d: \"%s\"\n", name, role, total, authLabel(row))
	if move {
		printAuthPriority(c, name, row, *priority, total, "Placed", "at")
	}
	return 0
}

func cmdAuthDisconnect(c *Ctx) int {
	name := authProviderName(strArg(c, "provider"))
	return authFailure(c, fmt.Errorf("Provider '%s' does not support remote account disconnection via `hermes auth disconnect`. Use `hermes auth logout %s` instead.", name, name))
}

func cmdAuthLogout(c *Ctx) int {
	name := authProviderName(strArg(c, "provider"))
	if sub := strings.TrimSpace(strArg(c, "sub")); sub != "" {
		return authFailure(c, fmt.Errorf("Provider '%s' does not support targeted logout with --sub %s; nothing was changed. Use `hermes auth remove %s <target>` to remove one credential, or run `hermes auth logout %s` without --sub to log out entirely.", name, pyval.Repr(sub), name, name))
	}
	store := oauth.DefaultStore()
	doc, err := store.Load()
	if err != nil {
		return authFailure(c, err)
	}
	cfg, err := config.LoadUser(home.ConfigPath())
	if err != nil {
		return authFailure(c, err)
	}
	configured, _ := config.GetNested(cfg, []string{"model", "provider"})
	current, _ := configured.(string)
	if name == "" {
		name = authString(doc, "active_provider")
		if name == "" && strings.HasPrefix(authCatalog.Providers[current].Kind, "oauth") {
			name = current
		}
		if name == "" {
			fmt.Fprintln(c.Stdout, "No provider is currently logged in.")
			return 0
		}
	}
	spec, known := authCatalog.Providers[name]
	if !known {
		fmt.Fprintln(c.Stdout, "Unknown provider: "+name)
		return 1
	}
	if name == "nous" {
		state, _ := store.ProviderStateWithSource(doc, name)
		if authString(state, "auth_method") == "anonymous" {
			fmt.Fprintln(c.Stdout, "You're not signed in. Free inference and connectors are always on. Run `hermes auth` to sign in with a Nous account.")
			return 0
		}
	}
	reset := strings.EqualFold(current, name) && name != "openrouter"
	cleared, err := store.ClearProviderAuth(name)
	if err != nil {
		return authFailure(c, err)
	}
	if !cleared && !reset {
		fmt.Fprintf(c.Stdout, "No auth state found for %s.\n", spec.Name)
		return 0
	}
	if reset {
		edits := []config.KV{{Key: "model.provider", Value: "auto"}}
		if _, ok := config.GetNested(cfg, []string{"model", "base_url"}); ok {
			edits = append(edits, config.KV{Key: "model.base_url", Value: provider.OpenRouterBaseURL})
		}
		if err := config.WriteConfigKeys(home.ConfigPath(), edits...); err != nil {
			return authFailure(c, err)
		}
	}
	fmt.Fprintf(c.Stdout, "Logged out of %s.\n", spec.Name)
	if !reset {
		fmt.Fprintln(c.Stdout, "Model provider configuration was unchanged.")
	} else if value, _ := config.GetEnvValuePreferDotenv("OPENROUTER_API_KEY"); value != "" {
		fmt.Fprintln(c.Stdout, "Hermes will use OpenRouter for inference.")
	} else {
		fmt.Fprintln(c.Stdout, "Run `hermes model` or configure an API key to use Hermes.")
	}
	return 0
}
