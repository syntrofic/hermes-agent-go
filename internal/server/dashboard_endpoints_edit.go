package server

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/modelpicker"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/provider"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func validateEndpointForm(w http.ResponseWriter, m *pyval.Map) bool {
	for _, k := range []string{"name", "base_url", "model"} {
		if _, ok := dashboardString(w, m, k); !ok {
			return false
		}
	}
	for _, k := range []string{"id", "api_key", "api_mode"} {
		if m.M[k] != nil {
			if _, ok := dashboardString(w, m, k); !ok {
				return false
			}
		}
	}
	if mode, ok := m.M["api_mode"].(string); ok && mode != "" && endpointMode(m) != mode {
		invalidDashboardField(w, "api_mode", "literal_error", "Invalid API mode")
		return false
	}
	for _, k := range []string{"discover_models", "make_default"} {
		if v, ok := m.Get(k); ok {
			if _, ok := v.(bool); !ok {
				invalidDashboardField(w, k, "bool_type", "Input should be a valid boolean")
				return false
			}
		}
	}
	if v := m.M["context_length"]; v != nil {
		if _, ok := v.(int64); !ok {
			invalidDashboardField(w, "context_length", "int_type", "Input should be a valid integer")
			return false
		}
	}
	for _, k := range []string{"models", "model_details"} {
		if m.M[k] == nil {
			continue
		}
		list, ok := m.M[k].([]any)
		if !ok {
			invalidDashboardField(w, k, "list_type", "Input should be a valid list")
			return false
		}
		for _, v := range list {
			if k == "models" {
				_, ok = v.(string)
			} else {
				row, _ := v.(*pyval.Map)
				_, ok = cfgGet(row, "id").(string)
			}
			if !ok {
				invalidDashboardField(w, k, "value_error", "Invalid model entry")
				return false
			}
		}
	}
	return true
}

func endpointEnvName(id string, entry *pyval.Map) string {
	key := endpointString(entry, "key_env")
	if strings.HasPrefix(key, "HERMES_CUSTOM_") || strings.HasPrefix(key, "HERMES_PROVIDER_") {
		return key
	}
	return config.ConfigPathAPIKeyEnv([]string{"providers", id, "api_key"})
}

func endpointReferenced(cfg *pyval.Map, key string, own *pyval.Map, otherThan string) bool {
	blocks := []any{cfg.M["model"], cfg.M["delegation"]}
	for _, section := range []string{"auxiliary", "providers", "custom_providers", "fallback_providers", "fallback_model"} {
		switch x := cfg.M[section].(type) {
		case []any:
			blocks = append(blocks, x...)
		case *pyval.Map:
			if section == "auxiliary" || section == "providers" {
				for _, id := range x.Keys {
					blocks = append(blocks, x.M[id])
				}
			} else {
				blocks = append(blocks, x)
			}
		}
	}
	for _, v := range blocks {
		m, ok := v.(*pyval.Map)
		if !ok || m == own {
			continue
		}
		if m.M["key_env"] != key && m.M["api_key_env"] != key && endpointString(m, "api_key") != "${"+key+"}" {
			continue
		}
		address := endpointString(m, "base_url", "url", "api", "baseUrl")
		if otherThan == "" || address != "" && dashboardRouteURL(address) != dashboardRouteURL(otherThan) {
			return true
		}
	}
	return false
}

type endpointSecretChange struct {
	key, value string
	remove     bool
}

func (c endpointSecretChange) commit(w http.ResponseWriter, root string, cfg *pyval.Map) bool {
	return commitEndpointChanges(w, root, cfg, []endpointSecretChange{c})
}

// Validate the complete key set before writing any part of a multi-slot
// assignment. One atomic .env replacement is rolled back if YAML fails.
func commitEndpointChanges(w http.ResponseWriter, root string, cfg *pyval.Map, changes []endpointSecretChange) bool {
	envPath := filepath.Join(root, ".env")
	var names []string
	var additions []string
	for _, c := range changes {
		if c.key == "" {
			continue
		}
		action := "set"
		if c.remove {
			action = "remove"
		}
		if err := modelpicker.CheckEnv(root, c.key, action); err != nil {
			writeJSON(w, 400, map[string]string{"detail": err.Error()})
			return false
		}
		names = append(names, c.key)
		if !c.remove {
			additions = append(additions, dotenv.FormatAssignment(c.key, c.value))
		}
	}
	var original []byte
	var existed, updated bool
	if len(names) > 0 {
		var err error
		original, err = os.ReadFile(envPath)
		existed = err == nil
		if err != nil && !os.IsNotExist(err) {
			configWriteFailure(w)
			return false
		}
		text, matched := dotenv.WithoutAssignments(dotenv.DecodeBytes(original), names)
		if len(additions) > 0 {
			if text != "" && !strings.HasSuffix(text, "\n") {
				text += "\n"
			}
			for _, line := range additions {
				text += line
				if !strings.HasSuffix(text, "\n") {
					text += "\n"
				}
			}
		}
		updated = len(matched) > 0 || len(additions) > 0
		if updated && dotenv.WriteLines(envPath, []string{text}, false) != nil {
			configWriteFailure(w)
			return false
		}
	}
	if err := config.SaveWebConfig(filepath.Join(root, "config.yaml"), cfg, false); err != nil {
		if updated {
			if existed {
				_ = dotenv.WriteLines(envPath, []string{string(original)}, false)
			} else {
				_ = os.Remove(envPath)
			}
		}
		configWriteFailure(w)
		return false
	}
	return true
}

func endpointAddModels(cfg, entry, body *pyval.Map, model string) {
	models := endpointSection(entry, "models")
	if names, ok := body.M["models"].([]any); ok {
		for _, raw := range names {
			if name := strings.TrimSpace(raw.(string)); name != "" {
				endpointSection(models, name)
			}
		}
	}
	if details, ok := body.M["model_details"].([]any); ok {
		for _, raw := range details {
			item := raw.(*pyval.Map)
			id := endpointString(item, "id")
			if id == "" {
				continue
			}
			row := endpointSection(models, id)
			for _, field := range []string{"canonical_model", "reasoning_effort"} {
				if v := endpointString(item, field); v != "" {
					row.Set(field, v)
				}
			}
			if alias := endpointString(item, "canonical_model"); id == model && alias != "" && alias != model {
				if effort := strings.ToLower(endpointString(item, "reasoning_effort")); slices.Contains([]string{"minimal", "low", "medium", "high", "xhigh", "max"}, effort) {
					endpointSection(endpointSection(cfg, "agent"), "reasoning_overrides").Set(alias, effort)
				}
				model = alias
			}
		}
	}
	entry.Set("model", model)
	row := endpointSection(models, model)
	if length, ok := body.M["context_length"].(int64); ok && length > 0 {
		entry.Set("context_length", length)
		row.Set("context_length", length)
	}
}

func upsertDashboardEndpoint(w http.ResponseWriter, root string, cfg, body *pyval.Map) (string, endpointSecretChange, bool) {
	reject := func(msg string) (string, endpointSecretChange, bool) {
		writeJSON(w, 400, map[string]string{"detail": msg})
		return "", endpointSecretChange{}, false
	}
	name, base, model := endpointString(body, "name"), strings.TrimRight(endpointString(body, "base_url"), "/"), endpointString(body, "model")
	if name == "" {
		return reject("name required")
	}
	if base == "" {
		return reject("base_url required")
	}
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Scheme != "https" && u.Scheme != "http" {
		return reject("base_url must include scheme and host")
	}
	if model == "" {
		return reject("model required")
	}
	id, prev, _ := lookupDashboardEndpoint(cfg, endpointString(body, "id", "name"))
	if prev == nil {
		prev = pyval.NewMap()
	}
	entry := config.DeepMerge(prev, pyval.NewMap())
	key := endpointEnvName(id, entry)
	submitted, explicit := body.M["api_key"].(string)
	submitted = strings.TrimSpace(submitted)
	if modelpicker.IsPreview(submitted) || config.IsEnvReference(submitted) {
		return reject(modelpicker.RejectedPreview)
	}
	for _, field := range []string{"base_url", "url", "api", "baseUrl"} {
		old := endpointString(prev, field)
		if field != "base_url" {
			entry.Delete(field)
		}
		if old == "" || provider.SameOrigin(old, base) {
			continue
		}
		if endpointOwnsManualKeys(root, id, endpointString(prev, "name"), base) {
			if explicit {
				return reject("Remove or reassign the old endpoint's manual pool keys before changing its address.")
			}
			return reject(fmt.Sprintf("The saved API key is for %s, not %s. Enter the API key for the new address to save this change.", old, base))
		}
		for _, field := range []string{"api_key", "key_env", "api_key_env", "key_cmd", "extra_headers", "apiKey", "keyEnv", "apiKeyEnv", "keyCmd", "extraHeaders"} {
			if entry.M[field] == nil || entry.M[field] == "" {
				continue
			}
			if !explicit {
				return reject(fmt.Sprintf("The saved API key is for %s, not %s. Enter the API key for the new address to save this change.", old, base))
			}
			entry.Delete(field)
		}
	}
	entry.Set("name", name)
	entry.Set("base_url", base)
	entry.Set("discover_models", body.M["discover_models"] != false)
	if mode, ok := body.M["api_mode"].(string); ok {
		entry.Delete("transport")
		if mode != "" {
			entry.Set("api_mode", mode)
		} else {
			entry.Delete("api_mode")
		}
	}
	endpointAddModels(cfg, entry, body, model)
	if raw := endpointString(entry, "api_key"); !explicit && raw != "" && !config.IsEnvReference(raw) {
		submitted = raw
	}
	var change endpointSecretChange
	if submitted != "" {
		old := dotenv.ParseFile(filepath.Join(root, ".env"))[key]
		if old != "" && old != submitted && endpointReferenced(cfg, key, prev, base) {
			return reject("refusing to overwrite " + key + ": another endpoint in config.yaml reads it and it holds a different key")
		}
		change = endpointSecretChange{key: key, value: submitted}
		entry.Set("key_env", key)
		entry.Delete("api_key")
	} else if explicit {
		if !endpointReferenced(cfg, key, prev, "") {
			change = endpointSecretChange{key: key, remove: true}
		}
		entry.Delete("key_env")
		entry.Delete("api_key")
	}
	endpointSection(cfg, "providers").Set(id, entry)
	if body.M["make_default"] == true {
		if _, ok := activateEndpoint(cfg, id, entry); !ok {
			return reject("custom endpoint is incomplete")
		}
	}
	return id, change, true
}

// The CLI can add credentials to a custom endpoint without a key in its
// config block. Keep these records bound to the address where they were
// entered, even for older pool entries without a recorded URL.
func endpointOwnsManualKeys(root, id, name, next string) bool {
	store := oauth.StoreAt(root, "")
	if !dashboardFileAllowed(store.Path) {
		return true
	}
	normalize := func(s string) string { return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), " ", "-") }
	for _, owner := range []string{normalize(id), "custom:" + normalize(name)} {
		rows, err := store.ReadCredentialPoolFor(owner)
		if err != nil {
			return true
		}
		for _, raw := range rows {
			row, ok := raw.(*pyval.Map)
			if !ok {
				continue
			}
			source := endpointString(row, "source")
			if source != "" && source != "manual" && !strings.HasPrefix(source, "manual:") {
				continue
			}
			address := endpointString(row, "base_url")
			if address == "" || !provider.SameOrigin(address, next) {
				return true
			}
		}
	}
	return false
}
