package cli

import (
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/provider"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

//go:embed auth_pool_catalog.json
var authCatalogJSON []byte

// scripts/dump_auth_pool_catalog.py exports only provider metadata. The auth
// registry is different from the model router, notably for "openai".
var authCatalog struct {
	Providers map[string]struct {
		Name, URL, Kind string
		Env             []string
	}
	Aliases       map[string]string
	Known, Listed []string
}

func init() {
	if err := json.Unmarshal(authCatalogJSON, &authCatalog); err != nil {
		panic(err)
	}
	Register("auth list", cmdAuthList)
	Register("auth status", cmdAuthStatus)
	Register("auth priority", cmdAuthPriority)
	Register("auth remove", cmdAuthRemove)
	Register("auth reset", cmdAuthReset)
}

func authVariable(dot map[string]string, key string) string {
	if value, ok := dot[key]; ok {
		return strings.TrimSpace(value)
	}
	return strings.TrimSpace(os.Getenv(key))
}

func authSourceSuppressed(doc *pyval.Map, name, source string) bool {
	m, _ := doc.M["suppressed_sources"].(*pyval.Map)
	if m == nil {
		return false
	}
	switch values := m.M[name].(type) {
	case []any:
		return slices.Contains(values, any(source))
	case *pyval.Map:
		_, ok := values.M[source]
		return ok
	}
	return false
}

// An environment source is borrowed. Store only its name and fingerprint,
// never its value. Check suppression again inside the same write lock.
func seedAuthEnv(store *oauth.Store, filter string) error {
	dot := dotenv.ParseFile(home.EnvPath())
	type ref struct{ name, key, fingerprint string }
	var refs []ref
	for name, spec := range authCatalog.Providers {
		if spec.Kind != "api_key" || filter != "" && filter != name {
			continue
		}
		for _, key := range spec.Env {
			value := authVariable(dot, key)
			if provider.HasUsableSecret(value) {
				refs = append(refs, ref{name, key, oauth.FingerprintSecretValue(value)})
			}
		}
	}
	if len(refs) == 0 {
		return nil
	}
	return store.Update(func(doc *pyval.Map) (bool, error) {
		changed := false
		pool := oauth.Section(doc, "credential_pool")
		for _, r := range refs {
			source := "env:" + r.key
			if authSourceSuppressed(doc, r.name, source) {
				continue
			}
			rows, ok := pool.M[r.name].([]any)
			if !ok && pool.M[r.name] != nil {
				continue
			}
			seen := false
			priority := 0
			for _, v := range rows {
				row, ok := v.(*pyval.Map)
				if !ok {
					continue
				}
				if authString(row, "source") == source || authString(row, "secret_fingerprint") == r.fingerprint || oauth.FingerprintSecretValue(row.M["access_token"]) == r.fingerprint {
					seen = true
					break
				}
				priority = max(priority, authPriority(row)+1)
			}
			if seen {
				continue
			}
			var id [3]byte
			if _, err := rand.Read(id[:]); err != nil {
				return false, err
			}
			row := pyval.NewMap()
			row.Set("id", hex.EncodeToString(id[:]))
			row.Set("priority", int64(priority))
			row.Set("label", r.key)
			row.Set("source", source)
			row.Set("secret_fingerprint", r.fingerprint)
			pool.Set(r.name, append(rows, authPersistRow(row, r.name)))
			changed = true
		}
		return changed, nil
	})
}

func authUsable(name, value string) bool {
	return provider.HasUsableSecret(value) && (name != "openrouter" || provider.LooksLikeOpenRouterKey(value))
}

func authApiKeyPresent(doc *pyval.Map, name string, rows []*pyval.Map) bool {
	dot := dotenv.ParseFile(home.EnvPath())
	if cfg, err := config.LoadUser(home.ConfigPath()); err == nil {
		owner, _ := config.GetNested(cfg, []string{"model", "provider"})
		if authProviderName(pyval.Str(owner)) == name {
			key, _ := config.GetNested(cfg, []string{"model", "key_env"})
			if k, ok := key.(string); ok && dotenv.NameRE.MatchString(k) && authUsable(name, authVariable(dot, k)) {
				return true
			}
		}
	}
	for _, key := range authCatalog.Providers[name].Env {
		if !authSourceSuppressed(doc, name, "env:"+key) && authUsable(name, authVariable(dot, key)) {
			return true
		}
	}
	for _, row := range rows {
		if authString(row, "last_status") != oauth.StatusDead && authUsable(name, authString(row, "access_token")) {
			return true
		}
	}
	return false
}

func authGuest(rows []*pyval.Map) bool {
	if len(rows) == 0 {
		return false
	}
	for _, row := range rows {
		if authString(row, "auth_method") != "anonymous" {
			return false
		}
	}
	return true
}

func printAuthGuest(c *Ctx) {
	fmt.Fprintln(c.Stdout, "nous: Nous · free tier · nous/welcome")
	fmt.Fprintln(c.Stdout, "  Run `hermes auth upgrade` to sign in with a Nous account, or /login inside a chat.")
}

// A local status check is read-only. It never performs OAuth refresh,
// starts an external CLI, or tests an API key against a live endpoint.
func cmdAuthStatus(c *Ctx) int {
	name := authProviderName(strArg(c, "provider"))
	if name == "" {
		return authFailure(c, fmt.Errorf("Provider is required. Example: `hermes auth status nous`."))
	}
	store := oauth.DefaultStore()
	doc, err := store.Load()
	if err != nil {
		return authFailure(c, err)
	}
	pool, err := store.ReadCredentialPool()
	if err != nil {
		return authFailure(c, err)
	}
	rows, err := authRows(pool, name)
	if err != nil {
		return authFailure(c, err)
	}
	state, _ := store.ProviderStateWithSource(doc, name)
	if name == "nous" && (authGuest(rows) || authString(state, "auth_method") == "anonymous") {
		printAuthGuest(c)
		return 0
	}
	kind := authCatalog.Providers[name].Kind
	loggedIn := false
	switch kind {
	case "api_key":
		loggedIn = authApiKeyPresent(doc, name, rows)
	case "oauth_device_code", "oauth_external", "oauth_minimax":
		for _, row := range rows {
			if authAvailable(row, time.Now(), len(rows) == 1) && authString(row, "access_token") != "" {
				loggedIn = true
				break
			}
		}
		if state != nil {
			tokens, _ := state.M["tokens"].(*pyval.Map)
			loggedIn = loggedIn || authString(state, "access_token") != "" || authString(tokens, "access_token") != "" || authString(state, "agent_key") != ""
		}
	case "aws_sdk":
		loggedIn = os.Getenv("AWS_ACCESS_KEY_ID") != "" && os.Getenv("AWS_SECRET_ACCESS_KEY") != ""
	}
	if !loggedIn {
		reason := ""
		switch name {
		case "openai-codex":
			reason = " (No Codex credentials stored. Run `hermes auth add openai-codex --type oauth` to authenticate.)"
		case "xai-oauth":
			reason = " (No xAI OAuth credentials stored. Select xAI Grok OAuth (SuperGrok / Premium+) in `hermes model`.)"
		}
		fmt.Fprintf(c.Stdout, "%s: logged out%s\n", name, reason)
		authNotice(c, name)
		return 0
	}
	fmt.Fprintf(c.Stdout, "%s: logged in\n", name)
	if state != nil && kind != "api_key" {
		for _, key := range []string{"auth_type", "client_id", "redirect_uri", "scope", "expires_at", "api_base_url"} {
			value := authString(state, key)
			if value == "" {
				continue
			}
			if key == "redirect_uri" || key == "api_base_url" {
				u, err := url.Parse(value)
				if err != nil || u.Host == "" {
					continue
				}
				u.User = nil
				u.RawQuery = ""
				u.Fragment = ""
				value = u.String()
			}
			fmt.Fprintf(c.Stdout, "  %s: %s\n", key, authPublic(state, value))
		}
	}
	return 0
}
