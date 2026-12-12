package cli

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Keep refresh destinations bound to provider registrations. A model route
// or inference base URL must never receive a saved OAuth refresh token.
var authRefreshURL = func(name string) string {
	switch name {
	case "openai-codex":
		return oauth.CodexOAuthTokenURL
	case "xai-oauth":
		return oauth.XaioAuthIssuer + "/oauth2/token"
	case "qwen-oauth":
		return oauth.QwenOAuthTokenURL
	case "minimax-oauth":
		return oauth.MinimaxOAuthGlobalPortal + "/oauth/token"
	case "nous":
		return oauth.DefaultNousPortalURL + "/api/oauth/token"
	}
	return ""
}

func authGrantClient() *http.Client {
	return &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func refreshAuthEntry(name string, row *pyval.Map) error {
	rt := authString(row, "refresh_token")
	now := time.Now()
	client := authGrantClient()
	if name == "anthropic" {
		result, err := oauth.RefreshAnthropicPure(context.Background(), oauth.AnthropicRefreshOpts{RefreshToken: rt, HTTP: client})
		if err != nil {
			return err
		}
		row.Set("access_token", result.AccessToken)
		if result.RefreshToken != "" {
			row.Set("refresh_token", result.RefreshToken)
		}
		row.Set("expires_at_ms", result.ExpiresAtMs)
	} else {
		endpoint := authRefreshURL(name)
		if name == "minimax-oauth" && authString(row, "region") == "cn" {
			endpoint = oauth.MinimaxOAuthCNPortal + "/oauth/token"
		}
		clientID := map[string]string{"openai-codex": oauth.CodexOAuthClientID, "xai-oauth": oauth.XaioAuthClientID, "qwen-oauth": oauth.QwenOAuthClientID, "minimax-oauth": oauth.MinimaxOAuthClientID, "nous": oauth.DefaultNousClientID}[name]
		result, err := oauth.RefreshForm(context.Background(), oauth.FormRefreshOpts{TokenURL: endpoint, ClientID: clientID, RefreshToken: rt, HTTP: client, Timeout: 20 * time.Second})
		if err != nil {
			return err
		}
		row.Set("access_token", result.AccessToken)
		if result.RefreshToken != "" {
			row.Set("refresh_token", result.RefreshToken)
		}
		if result.ExpiresIn > 0 {
			expires := now.Add(time.Duration(result.ExpiresIn) * time.Second)
			if name == "qwen-oauth" {
				row.Set("expires_at_ms", expires.UnixMilli())
			} else {
				row.Set("expires_at", oauth.UTCNowZ(expires))
			}
		}
	}
	row.Set("last_refresh", oauth.UTCNowZ(now))
	resetAuthRow(row)
	return nil
}

func cmdAuthRefresh(c *Ctx) int {
	var name, label string
	var index int
	store := oauth.DefaultStore()
	// Single-use grants must be refreshed under the store lock, including
	// the exchange. Another process cannot concurrently spend the same grant.
	err := store.Update(func(doc *pyval.Map) (bool, error) {
		pool := oauth.Section(doc, "credential_pool")
		name = authPoolName(pool, strArg(c, "provider"))
		rows, err := authRows(pool, name)
		if err != nil {
			return false, err
		}
		if len(rows) == 0 {
			return false, fmt.Errorf("No %s credentials in the pool.", name)
		}
		target := strings.TrimSpace(strArg(c, "target"))
		if target == "" {
			if len(rows) != 1 {
				return false, fmt.Errorf("%s has %d credentials; pass an index, entry id, or exact label (see `hermes auth list %s`).", name, len(rows), name)
			}
		} else {
			index, err = resolveAuthTarget(rows, target)
			if err != nil {
				message := err.Error()
				for _, candidate := range rows {
					message = authPublic(candidate, message)
				}
				return false, fmt.Errorf("%s Provider: %s.", message, name)
			}
		}
		row := rows[index]
		label = authLabel(row)
		canonical := authProviderName(name)
		isOAuth := authString(row, "auth_type") == "oauth"
		if canonical != name && isOAuth && authRefreshURL(canonical) != "" {
			return false, fmt.Errorf("%s credential #%d (%s) is stored under the alias pool %s, which only the %s pool can refresh. Sign in again with `hermes auth add %s --type oauth`.", name, index+1, label, pyval.Repr(name), canonical, canonical)
		}
		if !isOAuth || (authRefreshURL(name) == "" && name != "anthropic") || authString(row, "refresh_token") == "" {
			return false, fmt.Errorf("%s credential #%d (%s) is not a refreshable OAuth credential.", name, index+1, label)
		}
		if name == "nous" && authString(row, "source") != "device_code" {
			return false, fmt.Errorf("nous credential #%d (%s) is not a refreshable OAuth credential: only the device_code singleton supports refresh. Reauthenticate with `hermes auth add nous --type oauth`.", index+1, label)
		}
		if err := refreshAuthEntry(name, row); err != nil {
			return false, fmt.Errorf("Could not renew the %s sign-in for credential #%d (%s); the saved session is no longer valid. Sign in again with `hermes auth add %s --type oauth`.", authCatalog.Providers[name].Name, index+1, label, name)
		}
		if name == "nous" {
			state := oauth.Section(oauth.Section(doc, "providers"), name)
			for _, key := range []string{"access_token", "refresh_token", "expires_at", "last_refresh"} {
				if v, ok := row.Get(key); ok {
					state.Set(key, v)
				}
			}
		}
		return true, nil
	})
	if err != nil {
		return authFailure(c, err)
	}
	fmt.Fprintf(c.Stdout, "Refreshed %s credential #%d (%s); status: ok\n", name, index+1, label)
	return 0
}
