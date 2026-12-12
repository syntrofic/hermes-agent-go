package cli

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/provider"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
)

func init() { Register("fallback check", cmdFallbackCheck) }

// Keep the printable report separate from the runtime, which contains secrets.
type fallbackVerdict struct {
	Provider       string `json:"provider"`
	Model          string `json:"model"`
	BaseURL        string `json:"base_url"`
	APIMode        string `json:"api_mode"`
	AuthSource     string `json:"auth_source"`
	Configured     bool   `json:"configured"`
	AuthReady      bool   `json:"auth_ready"`
	InferenceReady *bool  `json:"inference_ready"`
	LatencyMS      *int64 `json:"latency_ms"`
	ModelReturned  string `json:"model_returned"`
	ErrorClass     string `json:"error_class"`
	Error          string `json:"error"`
	Ready          bool   `json:"ready"`
	Status         string `json:"status"`
}

func (v *fallbackVerdict) finish() {
	v.Ready = v.Configured && v.AuthReady && (v.InferenceReady == nil || *v.InferenceReady)
	v.Status = v.ErrorClass
	if v.Ready {
		v.Status = "ready (static)"
		if v.InferenceReady != nil {
			v.Status = "ready"
		}
	}
}

func fallbackEntryKey(entry *pyval.Map) string {
	if v := strings.TrimSpace(authString(entry, "api_key")); v != "" {
		return v
	}
	for _, key := range []string{"key_env", "api_key_env"} {
		name := authString(entry, key)
		if dotenv.NameRE.MatchString(name) {
			v, _ := config.GetEnvValuePreferDotenv(name)
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func fallbackClean(value, secret string) string {
	if secret != "" {
		value = strings.ReplaceAll(value, secret, "***")
	}
	return redact.Force(value)
}

func fallbackDisplayURL(raw, secret string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return fallbackClean(u.String(), secret)
}

// Resolve from the local pool without refreshing grants. The diagnostic must
// stay read-only even for an expired OAuth account.
func fallbackStoredKey(name string) (string, string) {
	store := oauth.DefaultStore()
	if pool, err := store.ReadCredentialPool(); err == nil {
		rows, _ := authRows(pool, name)
		for _, row := range rows {
			if !authAvailable(row, time.Now(), len(rows) == 1) {
				continue
			}
			if value := authString(row, "access_token"); provider.HasUsableSecret(value) {
				return value, authString(row, "base_url")
			}
		}
	}
	state, err := store.ProviderState(name)
	if err != nil || state == nil {
		return "", ""
	}
	tokens, _ := state.M["tokens"].(*pyval.Map)
	if tokens == nil {
		tokens = state
	}
	return authString(tokens, "access_token"), authString(state, "base_url")
}

func resolveFallbackCheck(entry *pyval.Map, endpoints map[string]*pyval.Map) (fallbackVerdict, provider.Runtime) {
	name := strings.ToLower(authString(entry, "provider"))
	key := fallbackEntryKey(entry)
	input := provider.Input{Requested: name, Model: authString(entry, "model"), BaseURL: normBaseURL(entry.M["base_url"]), APIKey: key}
	result := fallbackVerdict{Provider: fallbackClean(name, key), Model: fallbackClean(input.Model, key)}
	canonical := authProviderName(name)
	spec, known := provider.Lookup(name)
	meta, listed := authCatalog.Providers[canonical]
	source := ""
	credentialBase := meta.URL
	if spec.BaseURL != "" {
		credentialBase = spec.BaseURL
	}
	if endpoint := endpoints[name]; endpoint != nil {
		base := normBaseURL(endpoint.M["base_url"])
		if input.BaseURL == "" {
			input.BaseURL = base
		}
		if input.APIKey == "" && base != "" && provider.SameOrigin(base, input.BaseURL) {
			input.APIKey = fallbackEntryKey(endpoint)
			if input.APIKey != "" {
				key = input.APIKey
			}
		}
		if !known && input.BaseURL != "" {
			input.Requested = "custom"
		}
	}
	if input.APIKey == "" && name != "auto" && name != "custom" {
		if token, base := fallbackStoredKey(canonical); token != "" {
			input.APIKey = token
			source = "credential_pool"
			if base != "" {
				credentialBase = base
				if input.BaseURL == "" {
					input.BaseURL = base
				}
			}
		}
	}
	if input.APIKey == "" && spec.AuthType == provider.AuthOAuth {
		result.Configured = true
		result.ErrorClass = "auth"
		result.Error = fmt.Sprintf("Hermes is not logged into %s.", canonical)
		return result, provider.Runtime{}
	}
	// Additional API-key providers in the upstream metadata can use the
	// OpenAI-compatible wire even when absent from the runtime's small catalog.
	if !known && listed && meta.Kind == "api_key" && input.Requested != "custom" && name != "openai" && meta.URL != "" {
		if input.BaseURL == "" {
			input.BaseURL = meta.URL
		}
		for _, env := range meta.Env {
			if input.APIKey != "" {
				break
			}
			if value, _ := config.GetEnvValuePreferDotenv(env); provider.HasUsableSecret(value) {
				input.APIKey = value
				source = "env:" + env
			}
		}
		if input.APIKey == "" {
			result.Configured = true
			result.ErrorClass = "auth"
			result.Error = fmt.Sprintf("No usable credentials found for provider '%s'.", name)
			if len(meta.Env) > 0 {
				result.Error += " Set " + strings.Join(meta.Env, ", ") + "."
			}
			return result, provider.Runtime{}
		}
		input.Requested = "custom"
	}
	rt, err := provider.Resolve(input)
	if err != nil {
		result.Configured = provider.ErrorCode(err) != provider.CodeUnknown
		result.ErrorClass = "auth"
		result.Error = fallbackClean(err.Error(), key)
		if !result.Configured {
			result.ErrorClass = "config"
			result.Error = fmt.Sprintf("Unknown provider '%s'. Check 'hermes model' for available providers, or run 'hermes doctor' to diagnose config issues.", result.Provider)
		}
		return result, provider.Runtime{}
	}
	if source == "" {
		source = rt.Source
		if rt.Provider == "custom" {
			source = "direct-alias"
		} else if key != "" {
			source = "explicit"
		} else {
			for _, env := range spec.EnvVars {
				if value, _ := config.GetEnvValuePreferDotenv(env); value != "" && value == rt.APIKey {
					source = "env:" + env
					break
				}
			}
		}
	}
	if mode := strings.TrimSpace(authString(entry, "api_mode")); mode != "" {
		rt.APIMode = mode
	}
	result.Configured = true
	if key == "" && rt.APIKey != "" && rt.APIKey != provider.NoKeyPlaceholder && credentialBase != "" && !provider.SameOrigin(rt.BaseURL, credentialBase) {
		result.ErrorClass = "auth"
		result.Error = "The credential belongs to a different provider endpoint."
		return result, provider.Runtime{}
	}
	result.BaseURL = fallbackDisplayURL(rt.BaseURL, rt.APIKey)
	result.APIMode = rt.APIMode
	result.AuthSource = source
	result.AuthReady = rt.APIKey == provider.NoKeyPlaceholder || provider.HasUsableSecret(rt.APIKey)
	if !result.AuthReady {
		result.ErrorClass = "auth"
		result.Error = fmt.Sprintf("No usable credentials found for %s.", name)
	}
	return result, rt
}

func cmdFallbackCheck(c *Ctx) int {
	cfg, err := config.LoadUser(home.ConfigPath())
	if err != nil {
		return authFailure(c, err)
	}
	chain := FallbackChain(cfg)
	live := boolArg(c, "live")
	endpoints := configuredAuthEndpoints(cfg)
	results := make([]fallbackVerdict, len(chain))
	var wg sync.WaitGroup
	limit := make(chan struct{}, 8)
	for i, entry := range chain {
		r, rt := resolveFallbackCheck(entry, endpoints)
		results[i] = r
		if !live || !r.Configured || !r.AuthReady || r.Provider == "moa" || r.Provider == "auto" {
			continue
		}
		limit <- struct{}{}
		wg.Add(1)
		go func() { defer wg.Done(); defer func() { <-limit }(); probeFallback(&results[i], rt) }()
	}
	wg.Wait()
	ready := true
	for i := range results {
		results[i].finish()
		ready = ready && results[i].Ready
	}
	if boolArg(c, "json") {
		report := struct {
			Profile   string            `json:"profile"`
			Live      bool              `json:"live"`
			Ready     bool              `json:"ready"`
			CheckedAt string            `json:"checked_at"`
			Results   []fallbackVerdict `json:"results"`
		}{activeProfileName(), live, ready, time.Now().UTC().Format("2006-01-02T15:04:05.000000+00:00"), results}
		encoder := json.NewEncoder(c.Stdout)
		encoder.SetIndent("", "  ")
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(report); err != nil {
			return authFailure(c, err)
		}
	} else if len(results) == 0 {
		fmt.Fprint(c.Stdout, "\n  No fallback providers configured. Add one with: hermes fallback add\n\n")
	} else {
		printFallbackResults(c, results, live)
	}
	if !ready {
		return 1
	}
	return 0
}

func printFallbackResults(c *Ctx, results []fallbackVerdict, live bool) {
	mark := func(value *bool) string {
		if value == nil {
			return "—"
		}
		if *value {
			return "ok"
		}
		return "FAIL"
	}
	fmt.Fprintf(c.Stdout, "\n  %-3s%-44s%-8s%-8s%-8s%-10sStatus\n", "#", "Provider / model", "Config", "Auth", "Live", "Latency")
	for i, r := range results {
		latency := "—"
		if r.LatencyMS != nil {
			latency = fmt.Sprintf("%d ms", *r.LatencyMS)
		}
		var auth *bool
		if r.Configured {
			auth = &r.AuthReady
		}
		fmt.Fprintf(c.Stdout, "  %-3d%-44.43s%-8s%-8s%-8s%-10s%s\n", i+1, r.Provider+" / "+r.Model, mark(&r.Configured), mark(auth), mark(r.InferenceReady), latency, r.Status)
		if r.Error != "" {
			fmt.Fprintf(c.Stdout, "     %s\n", r.Error)
		}
	}
	fmt.Fprintln(c.Stdout)
	if !live {
		fmt.Fprint(c.Stdout, "  Static check only (no inference request sent). Use --live to send one minimal request per entry.\n\n")
	}
}
