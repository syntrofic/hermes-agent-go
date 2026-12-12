package modelpicker

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/provider"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// SelectionWarning returns an offline confirmation for the pinned cost
// and data training rules. It never sends a proposed model to a third party.
func SelectionWarning(slug, model, baseURL string) string {
	id := strings.TrimSpace(strings.ToLower(model))
	if slices.Contains(strings.Split(id, "-"), "contributor") {
		return catalog.Warnings["meta-unit-contributor"]
	}
	return catalog.Warnings[id]
}

func (i *Inventory) Recommended(slug string) record {
	slug = strings.ToLower(strings.TrimSpace(slug))
	var tier any
	model := ""
	if slug == "nous" {
		state, _ := i.store.ProviderStateWithSource(i.auth, "nous")
		tier = field(state, "auth_method") == "anonymous" || at(state, "free_tier") == true
		model = catalog.Defaults[slug]
	} else {
		for _, row := range i.Payload(Options{})["providers"].([]record) {
			if row["slug"] != slug {
				continue
			}
			ids := asStrings(row["models"])
			if len(ids) == 0 {
				break
			}
			model = catalog.Defaults[slug]
			if !slices.Contains(ids, model) {
				model = ids[0]
			}
			break
		}
	}
	return record{"provider": slug, "model": model, "free_tier": tier}
}

type MainRoute struct {
	Provider, Model, BaseURL, APIMode string
	KeyEnv, KeyRef                    string
	UserDefined                       bool
}

func (i *Inventory) declared(slug string) *pyval.Map {
	if p, ok := at(i.user, "providers", slug).(*pyval.Map); ok {
		return p
	}
	if p, ok := at(i.user, "providers", strings.TrimPrefix(slug, "custom:")).(*pyval.Map); ok {
		return p
	}
	rows, _ := at(i.user, "custom_providers").([]any)
	for _, entry := range rows {
		p, _ := entry.(*pyval.Map)
		if name := field(p, "name"); name != "" && slices.Contains(customAliases(name, "custom:"+strings.ToLower(strings.ReplaceAll(name, " ", "-"))), slug) {
			return p
		}
	}
	return nil
}

// MainSelection resolves a route without writing. A submitted address is
// only authoritative for a bare custom/local route; it cannot redirect a
// built-in provider's stored credentials.
func (i *Inventory) MainSelection(slug, model, base string, hasKey bool) (MainRoute, error) {
	slug = strings.ToLower(strings.TrimSpace(slug))
	model = strings.TrimSpace(model)
	var result MainRoute
	if slug == "" || model == "" {
		return result, errors.New("provider and model required for main")
	}
	p := i.declared(slug)
	if p == nil && catalog.Aliases[slug] != "" {
		slug = catalog.Aliases[slug]
	}
	bare := slug == "custom" || slug == "local"
	if !bare {
		base = ""
	}
	if bare && base != "" && safeAddress(field(p, "base_url", "api_url")) != safeAddress(base) {
		p = nil
	}
	if i.excluded(slug) {
		return result, errors.New("Provider is disabled: " + slug)
	}
	spec, known := Registry(slug)
	if _, exists := catalog.Curated[slug]; !known && !exists && p == nil && !bare && slug != "moa" {
		if !strings.Contains(model, "/") {
			return result, errors.New("Unknown provider: " + slug)
		}
		slug = "openrouter"
		spec, known = Registry(slug)
	}
	if p != nil {
		if base == "" {
			base = field(p, "base_url", "api_url", "api")
		}
		result.UserDefined = true
		result.KeyEnv = field(p, "key_env", "api_key_env")
		if ptr := field(p, "api_key"); config.IsEnvReference(ptr) {
			result.KeyRef = ptr
		}
		result.APIMode = field(p, "api_mode")
	} else if bare {
		if base == "" && (i.Provider == "custom" || i.Provider == "local") {
			base = i.BaseURL
		}
		if base == "" {
			return result, errors.New("Custom provider requires a base URL.")
		}
		result.UserDefined = true
		slug = "custom"
	} else {
		if known && spec.Auth == "api_key" && !hasKey && !i.authenticated(slug, false) && len(spec.Env) > 0 {
			return result, fmt.Errorf("%s is not connected: no API key or login was found for it. Add one with `hermes auth add %s`, or pick a connected provider in /model.\n  Details: No usable credentials found for provider '%s'. Set %s.", slug, slug, slug, strings.Join(spec.Env, " or "))
		}
		if known && strings.HasPrefix(spec.Auth, "oauth") && !i.authenticated(slug, false) {
			return result, fmt.Errorf("%s is not connected: no API key or login was found for it. Add one with `hermes auth add %s`, or pick a connected provider in /model.", slug, slug)
		}
		base = spec.Base
		if spec.BaseEnv != "" && i.env[spec.BaseEnv] != "" {
			base = i.env[spec.BaseEnv]
		}
		if builtin, ok := provider.Lookup(slug); ok {
			if base == "" {
				base = builtin.BaseURL
			}
			result.APIMode = builtin.APIMode
		}
		if slug != "openrouter" && slug != "nous" {
			for _, prefix := range []string{slug + "/", strings.TrimSuffix(slug, "-api") + "/"} {
				if strings.HasPrefix(strings.ToLower(model), prefix) {
					model = model[len(prefix):]
					break
				}
			}
		}
	}
	if model == "" {
		return result, errors.New("model required for main")
	}
	if base != "" {
		parsed, err := url.Parse(base)
		if err != nil || safeAddress(base) == "" || parsed.RawQuery != "" || parsed.Fragment != "" {
			return result, errors.New("Invalid model base URL.")
		}
		base = safeAddress(base)
	}
	if result.APIMode == "" && base != "" {
		result.APIMode = "chat_completions"
	}
	result.Provider, result.Model, result.BaseURL = slug, model, base
	return result, nil
}

func ClearEndpointCredentials(row *pyval.Map) {
	for _, key := range []string{"api_key", "api", "api_key_env", "key_env", "api_mode", "extra_headers"} {
		row.Delete(key)
	}
}

func (r MainRoute) Apply(cfg *pyval.Map) {
	model, _ := cfg.M["model"].(*pyval.Map)
	if model == nil {
		model = pyval.NewMap()
		cfg.Set("model", model)
	}
	changed := !strings.EqualFold(field(model, "provider"), r.Provider) || safeAddress(field(model, "base_url")) != r.BaseURL
	if changed || field(model, "default", "name") != r.Model {
		model.Delete("context_length")
	}
	if changed {
		ClearEndpointCredentials(model)
	} else if !r.UserDefined {
		model.Delete("api_key")
		model.Delete("api")
	}
	model.Set("provider", r.Provider)
	model.Set("default", r.Model)
	for _, k := range []string{"base_url", "api_mode", "name", "model", "api_base"} {
		model.Delete(k)
	}
	if r.BaseURL != "" {
		model.Set("base_url", r.BaseURL)
	}
	if r.APIMode != "" {
		model.Set("api_mode", r.APIMode)
	}
	if r.KeyEnv != "" {
		model.Set("key_env", r.KeyEnv)
		model.Delete("api_key")
	} else if r.KeyRef != "" {
		model.Set("api_key", r.KeyRef)
		model.Delete("key_env")
	}
}

// WriteProfileModel uses the launch profile to validate a selection when
// creating a profile. It never copies literal keys from that profile.
func WriteProfileModel(root, providerName, model, validateIn, baseURL string) error {
	if validateIn == "" {
		validateIn = root
	}
	path := filepath.Join(root, "config.yaml")
	ConfigLock.Lock()
	defer ConfigLock.Unlock()
	if !regularOrMissing(path) || home.Managed(root) {
		return errors.New("Profile configuration is read-only.")
	}
	inv, err := Load(validateIn, Options{})
	if err != nil {
		return errors.New("Could not read model configuration.")
	}
	route, err := inv.MainSelection(providerName, model, baseURL, false)
	if err != nil {
		return err
	}
	cfg, err := config.LoadUser(path)
	if err != nil {
		return errors.New("Could not read profile configuration.")
	}
	cfg = config.Canonicalize(cfg)
	if root != validateIn {
		route.KeyRef, route.KeyEnv = "", ""
	}
	route.Apply(cfg)
	return config.SaveWebConfig(path, cfg, false)
}
