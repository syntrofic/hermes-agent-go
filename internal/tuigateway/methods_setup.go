package tuigateway

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/provider"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Official methods_config.py setup.status / setup.runtime_check (stdio, no
// free-tier boot record): provider_configured from the cheap inventory;
// runtime_check resolves the startup model + optional provider pin.

// preferredSilentDefaultModel is official models_catalog_static.PREFERRED_SILENT_DEFAULT_MODEL.
const preferredSilentDefaultModel = "z-ai/glm-5.3"

const msgNoProviderConfigured = "Hermes is not connected to any AI provider yet. Run `hermes model` to pick one, type `/login` in chat, or add a key with `hermes auth add <provider>`. (Advanced: put an API key such as OPENROUTER_API_KEY in %s/.env.)"

const msgNoAnthropic = "No Anthropic credentials found. Run 'hermes auth add anthropic' to sign in, or set ANTHROPIC_TOKEN / ANTHROPIC_API_KEY."

var setupProviderEnvVars = []string{
	"OPENROUTER_API_KEY", "OPENAI_API_KEY", "ANTHROPIC_API_KEY", "ANTHROPIC_TOKEN", "OPENAI_BASE_URL",
}

func init() {
	Register("setup.status", func(c Conn, rid any, params map[string]any) any {
		profile := strings.TrimSpace(strOrEmpty(params["profile"]))
		if profile != "" {
			if !profileExistsOnBackend(profile) {
				return OK(rid, map[string]any{"ok": false, "profile": params["profile"], "error": "Profile '" + profile + "' does not exist on this backend."})
			}
		}
		// No free-tier boot record on this serve slice → live probe only.
		out := map[string]any{"provider_configured": hasAnyProviderConfigured(profile != "")}
		if profile != "" {
			out["profile"] = profile
		}
		return OK(rid, out)
	})

	Register("setup.runtime_check", func(c Conn, rid any, params map[string]any) any {
		profile := strings.TrimSpace(strOrEmpty(params["profile"]))
		if profile != "" {
			if !profileExistsOnBackend(profile) {
				return OK(rid, map[string]any{"ok": false, "profile": params["profile"], "error": "Profile '" + profile + "' does not exist on this backend."})
			}
		}
		requested := strings.TrimSpace(strOrEmpty(params["provider"]))
		model := startupModel()
		providerConfigured := hasAnyProviderConfigured(profile != "")
		scoped := map[string]any{}
		if profile != "" {
			scoped["profile"] = profile
		}

		var rt provider.Runtime
		var err error
		if requested != "" {
			rt, err = resolveForSetup(requested, model)
		} else {
			rt, err = resolveForSetup("", model)
		}
		blamed := requested
		if blamed == "" {
			blamed = strings.TrimSpace(configModelProvider())
		}
		if blamed == "" && rt.Provider != "" {
			blamed = rt.Provider
		}
		if blamed == "" {
			blamed = "provider"
		}

		fail := func(errorText, source string) any {
			out := map[string]any{"ok": false, "provider": blamed, "model": model, "source": source, "error": errorText}
			for k, v := range scoped {
				out[k] = v
			}
			return OK(rid, out)
		}

		if !providerConfigured && rt.Provider == "bedrock" && (rt.Source == "iam-role" || rt.Source == "aws-sdk-default-chain") {
			return fail("No Hermes provider is configured.", rt.Source)
		}
		if err != nil || !runtimeHasCredentials(rt) {
			// Official: when nothing is configured and no explicit provider was
			// asked, AuthError no_provider_configured replaces the resolve error.
			if !providerConfigured && requested == "" {
				out := map[string]any{"ok": false, "error": noProviderConfiguredMessage()}
				for k, v := range scoped {
					out[k] = v
				}
				return OK(rid, out)
			}
			msg := ""
			if strings.EqualFold(blamed, "anthropic") || strings.EqualFold(requested, "anthropic") {
				msg = msgNoAnthropic
			} else if err != nil {
				msg = err.Error()
			} else {
				msg = "No usable credentials found for " + blamed + "."
			}
			out := map[string]any{"ok": false, "error": msg}
			for k, v := range scoped {
				out[k] = v
			}
			return OK(rid, out)
		}
		out := map[string]any{
			"ok": true, "provider": rt.Provider, "model": firstNonEmpty(rt.Model, model),
			"source": rt.Source, "free_tier_route": false,
		}
		for k, v := range scoped {
			out[k] = v
		}
		return OK(rid, out)
	})
}

func profileExistsOnBackend(name string) bool {
	canon, err := home.NormalizeProfileName(name)
	if err != nil {
		return false
	}
	if canon == "default" {
		return true
	}
	root := home.DefaultRoot()
	return home.NamedProfileIsLive(filepath.Join(root, "profiles", canon))
}

func hasAnyProviderConfigured(strictProfile bool) bool {
	_ = strictProfile // named-profile secret scope: later; same home for now
	for _, v := range setupProviderEnvVars {
		if strings.TrimSpace(os.Getenv(v)) != "" {
			return true
		}
	}
	if dotenvHasProviderKey(home.EnvPath(), setupProviderEnvVars) {
		return true
	}
	// auth.json logged-in + welcome trial: later (recordings use .env only).
	cfg, err := config.Load(home.ConfigPath())
	if err == nil && cfg != nil {
		if raw, ok := cfg.Get("model"); ok {
			if m, ok := raw.(*pyval.Map); ok {
				for _, k := range []string{"provider", "base_url", "api_key"} {
					if v, ok := m.Get(k); ok && strings.TrimSpace(pyval.Str(v)) != "" && pyval.Str(v) != "None" {
						return true
					}
				}
			}
		}
	}
	return false
}

func dotenvHasProviderKey(path string, keys []string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	want := map[string]bool{}
	for _, k := range keys {
		want[k] = true
	}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || !want[strings.TrimSpace(k)] {
			continue
		}
		v = strings.TrimSpace(v)
		v = strings.Trim(v, `"'`)
		if v != "" {
			return true
		}
	}
	return false
}

func startupModel() string {
	if m := strings.TrimSpace(os.Getenv("HERMES_MODEL")); m != "" {
		return m
	}
	if m := strings.TrimSpace(os.Getenv("HERMES_INFERENCE_MODEL")); m != "" {
		return m
	}
	cfg, err := config.Load(home.ConfigPath())
	if err == nil && cfg != nil {
		if raw, ok := cfg.Get("model"); ok {
			switch v := raw.(type) {
			case string:
				if s := strings.TrimSpace(v); s != "" {
					return s
				}
			case *pyval.Map:
				if d, ok := v.Get("default"); ok {
					if s := strings.TrimSpace(pyval.Str(d)); s != "" && s != "None" {
						return s
					}
				}
			}
		}
	}
	return preferredSilentDefaultModel
}

func configModelProvider() string {
	cfg, err := config.Load(home.ConfigPath())
	if err != nil || cfg == nil {
		return ""
	}
	raw, ok := cfg.Get("model")
	if !ok {
		return ""
	}
	m, ok := raw.(*pyval.Map)
	if !ok {
		return ""
	}
	v, _ := m.Get("provider")
	return strings.TrimSpace(pyval.Str(v))
}

// resolveForSetup mirrors official readiness resolve: openai with no key is
// accepted as custom/direct-alias/no-key-required (runtime_has_credentials),
// while provider.Resolve still refuses that for live chat (P9a).
func resolveForSetup(requested, model string) (provider.Runtime, error) {
	rt, err := provider.Resolve(provider.Input{Requested: requested, Model: model})
	if err == nil {
		return rt, nil
	}
	if strings.EqualFold(requested, "openai") && strings.Contains(err.Error(), "OPENAI_API_KEY") {
		return provider.Runtime{
			Provider: "custom", Requested: "openai", APIMode: "chat_completions",
			BaseURL: provider.OpenAIAPIBaseURL, APIKey: provider.NoKeyPlaceholder,
			Source: "direct-alias", Model: model,
		}, nil
	}
	return rt, err
}

func runtimeHasCredentials(rt provider.Runtime) bool {
	if rt.APIKey == provider.NoKeyPlaceholder || rt.APIKey == "aws-sdk" {
		return true
	}
	return provider.HasUsableSecret(rt.APIKey)
}

func missingCredentialsSuffix(providerName string) string {
	switch strings.ToLower(providerName) {
	case "anthropic":
		return " " + msgNoAnthropic // unused when we replace whole message
	default:
		return ""
	}
}

func noProviderConfiguredMessage() string {
	return "Hermes is not connected to any AI provider yet. Run `hermes model` to pick one, type `/login` in chat, or add a key with `hermes auth add <provider>`. (Advanced: put an API key such as OPENROUTER_API_KEY in " + home.Display() + "/.env.)"
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
