package cli

import (
	"cmp"
	"errors"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

type proxyCredential struct{ bearer, base, expires string }

var errProxyAuth = errors.New("The upstream credential is unavailable. Sign in again before retrying.")

func (a proxyAdapter) authenticated() bool {
	store := oauth.DefaultStore()
	if a.name == "nous" {
		doc, err := store.Load()
		if err != nil {
			return false
		}
		state := subMap(subMap(doc, "providers"), "nous")
		return authString(state, "agent_key") != "" || authString(state, "access_token") != "" && authString(state, "refresh_token") != ""
	}
	pool, err := store.ReadCredentialPool()
	if err != nil {
		return false
	}
	rows, err := authRows(pool, "xai-oauth")
	if err != nil {
		return false
	}
	for _, entry := range rows {
		if authAvailable(entry, time.Now(), len(rows) == 1) && authString(entry, "access_token") != "" {
			return true
		}
	}
	if len(rows) == 0 {
		state, _ := store.ProviderState("xai-oauth")
		return authString(state, "access_token") != ""
	}
	return false
}

func proxyExpired(row *pyval.Map) bool {
	exp, ok := oauth.ParseAbsoluteTimestamp(row.M["expires_at"])
	return ok && exp < float64(time.Now().Unix()+30)
}

// A stored inference URL may originate in a token response. A developer
// override is accepted only from the launch environment, never from the client.
func proxyNousBase(row *pyval.Map) string {
	if override := strings.TrimSpace(os.Getenv("NOUS_INFERENCE_BASE_URL")); override != "" {
		if !validSecretServer(override) {
			return ""
		}
		return strings.TrimRight(override, "/")
	}
	raw := strings.TrimRight(authString(row, "inference_base_url"), "/")
	u, err := url.Parse(raw)
	if err == nil && u.Scheme == "https" && validSecretServer(raw) && (u.Hostname() == "inference-api.nousresearch.com" || u.Hostname() == "welcome-api.nousresearch.com") {
		return raw
	}
	return oauth.DefaultNousInferenceURL
}

func (a proxyAdapter) credential(status int, failed string) (proxyCredential, error) {
	var out proxyCredential
	if status != 0 && status != 401 && (a.name != "xai" || status != 429) {
		return out, errProxyAuth
	}
	store := oauth.DefaultStore()
	if a.name == "nous" {
		err := store.ProviderTx("nous", 15*time.Second, func(doc, row *pyval.Map, source string) error {
			if row == nil {
				return errProxyAuth
			}
			secret := cmp.Or(authString(row, "access_token"), authString(row, "agent_key"))
			if proxyExpired(row) || status == 401 && secret == failed {
				if authString(row, "refresh_token") == "" || refreshAuthEntry("nous", row) != nil {
					return errProxyAuth
				}
				if err := store.SaveProviderStateToSource(doc, "nous", row, source); err != nil {
					return errProxyAuth
				}
				secret = authString(row, "access_token")
			}
			base := proxyNousBase(row)
			if secret == "" || base == "" {
				return errProxyAuth
			}
			out = proxyCredential{secret, base, authString(row, "expires_at")}
			return nil
		})
		if err != nil {
			return proxyCredential{}, errProxyAuth
		}
		return out, nil
	}
	err := store.Update(func(doc *pyval.Map) (bool, error) {
		rows, err := authRows(oauth.Section(doc, "credential_pool"), "xai-oauth")
		if err != nil {
			return false, err
		}
		if len(rows) == 0 {
			if state := subMap(subMap(doc, "providers"), "xai-oauth"); state != nil {
				rows = append(rows, state)
			}
		}
		dirty := false
		for _, row := range rows {
			if !authAvailable(row, time.Now(), len(rows) == 1) {
				continue
			}
			token := authString(row, "access_token")
			if token == "" {
				continue
			}
			if token == failed || proxyExpired(row) {
				if status != 429 && authString(row, "refresh_token") != "" && refreshAuthEntry("xai-oauth", row) == nil {
					dirty = true
					token = authString(row, "access_token")
				}
				if token == failed || proxyExpired(row) {
					if status != 0 && token == failed {
						row.Set("last_status", oauth.StatusExhausted)
						row.Set("last_error_code", int64(status))
						row.Set("last_status_at", time.Now().Unix())
						dirty = true
					}
					continue
				}
			}
			base := strings.TrimRight(cmp.Or(authString(row, "base_url"), oauth.DefaultXaiOAuthBaseURL), "/")
			u, err := url.Parse(base)
			if err != nil || !validSecretServer(base) || u.Scheme == "https" && u.Hostname() != "api.x.ai" {
				continue
			}
			out = proxyCredential{token, base, authString(row, "expires_at")}
			break
		}
		return dirty, nil
	})
	if err != nil || out.bearer == "" {
		return proxyCredential{}, errProxyAuth
	}
	return out, nil
}
