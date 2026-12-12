package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/accountusage"
	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/provider"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func init() { Register("usage", cmdUsage) }
func cmdUsage(c *Ctx) int {
	cfg, _ := config.Load(home.ConfigPath())
	var model *pyval.Map
	if cfg != nil {
		model, _ = cfg.M["model"].(*pyval.Map)
	}
	name := "auto"
	for _, value := range []string{strArg(c, "provider"), authString(model, "provider"), usageEnv("HERMES_INFERENCE_PROVIDER")} {
		if value = strings.TrimSpace(value); value != "" {
			name = strings.ToLower(value)
			break
		}
	}
	cred, reason := usageCredential(name, model)
	var snapshot accountusage.Snapshot
	if reason == "" {
		client := accountusage.Client{}
		data, e := client.Fetch(context.Background(), name, cred)
		if e != nil {
			reason = "the fetch failed: " + e.Error()
		} else {
			snapshot = data
		}
	}
	if reason != "" {
		fmt.Fprintf(c.Stderr, "No account usage available for provider '%s': %s.\n", memoryText(name), reason)
		return 1
	}
	if boolArg(c, "json") {
		fmt.Fprintln(c.Stdout, snapshot.JSON())
	} else {
		fmt.Fprintln(c.Stdout, snapshot.Render(time.Now()))
	}
	return 0
}

func usageEnv(keys ...string) string {
	for _, k := range keys {
		if v, _ := config.GetEnvValuePreferDotenv(k); strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func usageToken(row *pyval.Map) string {
	if v := authString(row, "access_token"); v != "" {
		return v
	}
	return authString(row, "api_key")
}

func usageCodexBase(base string, model *pyval.Map) string {
	if override := usageEnv("HERMES_CODEX_BASE_URL"); override != "" {
		return override
	}
	if base == "" || strings.TrimRight(base, "/") == accountusage.CodexDefault {
		if authString(model, "provider") == "openai-codex" && authString(model, "base_url") != "" {
			return authString(model, "base_url")
		}
		return accountusage.CodexDefault
	}
	return base
}

// usageCredential never starts a login flow or queries a different account
// when one is explicitly configured and its request fails.
func usageCredential(name string, model *pyval.Map) (accountusage.Credential, string) {
	var cred accountusage.Credential
	store := oauth.DefaultStore()
	doc, e := store.Load()
	if e != nil {
		doc = oauth.EmptyStore()
	}
	switch name {
	case "openai-codex":
		state, source := store.ProviderStateWithSource(doc, name)
		if state != nil {
			row, _ := state.M["tokens"].(*pyval.Map)
			if row == nil {
				row = state
			}
			if token := authString(row, "access_token"); token != "" {
				cred.Token = token
				cred.BaseURL = usageCodexBase("", nil)
				cred.AccountID = authString(row, "account_id")
				if authString(row, "refresh_token") != "" {
					cred.Refresh = usageRefresh(source, name, row, true)
				}
				return cred, ""
			}
		}
	case "anthropic":
		if token := usageEnv("ANTHROPIC_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY"); token != "" {
			cred.Token = token
			return cred, ""
		}
	case "openrouter":
		rt, e := provider.Resolve(provider.Input{Requested: name, Model: "usage"})
		if e == nil && rt.APIKey != "" {
			cred.Token = rt.APIKey
			cred.BaseURL = rt.BaseURL
			return cred, ""
		}
	default:
		return cred, "the provider has no usage endpoint"
	}
	source := store.Path
	pool := oauth.Section(doc, "credential_pool")
	rows, _ := authRows(pool, name)
	if len(rows) == 0 && store.GlobalPath != "" {
		if shared, e := oauth.LoadFile(store.GlobalPath); e == nil {
			source = store.GlobalPath
			rows, _ = authRows(oauth.Section(shared, "credential_pool"), name)
		}
	}
	for _, row := range rows {
		token := usageToken(row)
		if token == "" || !authAvailable(row, time.Now(), len(rows) == 1) || row.M["disabled"] == true {
			continue
		}
		cred.Token = token
		base := authString(row, "base_url")
		switch name {
		case "openai-codex":
			cred.BaseURL = usageCodexBase(base, model)
		case "anthropic":
			if authString(row, "source") == "claude_code" {
				continue
			}
		case "openrouter":
			cred.BaseURL = base
			if cred.BaseURL == "" {
				cred.BaseURL = provider.OpenRouterBaseURL
			}
		}
		if name != "openrouter" && authString(row, "refresh_token") != "" && authString(row, "auth_type") == "oauth" {
			cred.Refresh = usageRefresh(source, name, row, false)
		}
		return cred, ""
	}
	if name == "anthropic" {
		// Claude owns this file and its rotating refresh grant. Use the active
		// access token only and never change a Claude installation.
		dir := usageEnv("CLAUDE_CONFIG_DIR")
		if dir == "" {
			if h, e := os.UserHomeDir(); e == nil {
				dir = filepath.Join(h, ".claude")
			}
		}
		if dir != "" {
			path := filepath.Join(dir, ".credentials.json")
			if st, e := os.Lstat(path); e == nil && st.Mode().IsRegular() && st.Size() < 1<<20 {
				if b, e := os.ReadFile(path); e == nil {
					if v, e := pyval.FromJSON(b); e == nil {
						if m, ok := v.(*pyval.Map); ok {
							if state, ok := m.M["claudeAiOauth"].(*pyval.Map); ok && authString(state, "accessToken") != "" {
								return accountusage.Credential{Token: authString(state, "accessToken")}, ""
							}
						}
					}
				}
			}
		}
	}
	if name == "openai-codex" && len(rows) > 0 {
		return accountusage.Credential{}, "every configured credential is cooling down or disabled"
	}
	return accountusage.Credential{}, "no credential is configured for it"
}

func usageRefresh(path, name string, original *pyval.Map, singleton bool) func() (string, error) {
	stale := authString(original, "access_token")
	id := authString(original, "id")
	grant := authString(original, "refresh_token")
	staleError := errors.New("usage credential changed")
	return func() (string, error) {
		if path == "" || stale == "" || grant == "" {
			return "", staleError
		}
		store := oauth.Store{Path: path}
		var token string
		err := store.Update(func(doc *pyval.Map) (bool, error) {
			pool := oauth.Section(doc, "credential_pool")
			rows, e := authRows(pool, name)
			if e != nil {
				return false, e
			}
			var row, state *pyval.Map
			if singleton {
				state, _ = oauth.Section(doc, "providers").M[name].(*pyval.Map)
				if state == nil {
					return false, staleError
				}
				row, _ = state.M["tokens"].(*pyval.Map)
				if row == nil {
					row = state
				}
			} else {
				for _, candidate := range rows {
					if authString(candidate, "id") == id && authString(candidate, "access_token") == stale && authString(candidate, "refresh_token") == grant {
						if row != nil {
							return false, staleError
						}
						row = candidate
					}
				}
			}
			if row == nil || authString(row, "access_token") != stale || authString(row, "refresh_token") != grant {
				return false, staleError
			}
			if err := refreshAuthEntry(name, row); err != nil {
				return false, err
			}
			token = authString(row, "access_token")
			if singleton {
				if state != row {
					state.Set("last_refresh", row.M["last_refresh"])
				}
				for _, mirror := range rows {
					// Update mirrors only when they actually share the same token pair.
					if authString(mirror, "auth_type") != "oauth" || authString(mirror, "access_token") != stale || authString(mirror, "refresh_token") != grant {
						continue
					}
					for _, key := range []string{"access_token", "refresh_token", "expires_at", "last_refresh"} {
						if v, ok := row.Get(key); ok {
							mirror.Set(key, v)
						}
					}
					resetAuthRow(mirror)
				}
			}
			return true, nil
		})
		return token, err
	}
}
