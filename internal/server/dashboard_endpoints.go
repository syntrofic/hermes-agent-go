package server

import (
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

const customEndpointPath = "/api/providers/custom-endpoints"

func (s *Server) registerCustomEndpoints(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/providers/validate", s.handleProviderProbe)
	mux.HandleFunc("POST "+customEndpointPath+"/validate", s.handleProviderProbe)
	for _, route := range []string{"GET " + customEndpointPath, "POST " + customEndpointPath, "POST " + customEndpointPath + "/{endpoint_id}/activate", "DELETE " + customEndpointPath + "/{endpoint_id}"} {
		mux.HandleFunc(route, s.handleCustomEndpoint)
	}
}

func endpointString(m *pyval.Map, keys ...string) string {
	for _, k := range keys {
		if s, ok := cfgGet(m, k).(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func endpointMode(entry *pyval.Map) string {
	switch strings.ToLower(endpointString(entry, "api_mode", "transport")) {
	case "chat_completions", "openai", "openai_chat", "openai-chat", "chat-completions", "chatcompletions":
		return "chat_completions"
	case "codex_responses", "responses", "openai_responses", "openai-responses":
		return "codex_responses"
	case "anthropic_messages", "anthropic", "anthropic-messages", "messages":
		return "anthropic_messages"
	}
	return ""
}

var endpointSlugChars = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

func endpointSlug(id string) string {
	s := strings.ToLower(strings.Trim(endpointSlugChars.ReplaceAllString(id, "-"), "-_"))
	if s == "" {
		return "custom"
	}
	return s
}

func endpointModels(entry *pyval.Map) []string {
	out := []string{}
	add := func(s string) {
		if s = strings.TrimSpace(s); s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	add(endpointString(entry, "model", "default_model"))
	switch models := entry.M["models"].(type) {
	case *pyval.Map:
		for _, id := range models.Keys {
			add(id)
		}
	case []any:
		for _, id := range models {
			if s, ok := id.(string); ok {
				add(s)
			}
		}
	}
	return out
}

func endpointSelected(model *pyval.Map, id string, entry *pyval.Map) bool {
	name := strings.TrimPrefix(strings.ToLower(endpointString(model, "provider")), "custom:")
	return name != "" && (name == strings.ToLower(id) || name == strings.ToLower(endpointString(entry, "name")))
}

func customEndpointRows(cfg *pyval.Map) map[string]any {
	active, _ := cfg.M["model"].(*pyval.Map)
	provider := endpointString(active, "provider")
	current := endpointString(active, "default", "name")
	base := endpointString(active, "base_url")
	bare := strings.EqualFold(provider, "custom") && base != ""
	seen := map[string]bool{}
	rows := []map[string]any{}
	hasActive := false
	add := func(entry *pyval.Map, id, name, url, source string, selected bool) {
		if entry == nil || url == "" || seen[id] {
			return
		}
		if name == "" {
			name = id
		}
		models := endpointModels(entry)
		if source == "direct-config" {
			models = []string{}
			if current != "" {
				models = []string{current}
			}
		}
		model := ""
		if len(models) > 0 {
			model = models[0]
		}
		var preview any
		if key := endpointString(entry, "api_key"); key != "" {
			preview = dashboardPreview(key)
		} else if k := endpointString(entry, "key_env"); k != "" {
			preview = "${" + k + "}"
		}
		row := map[string]any{"id": id, "name": name, "base_url": url, "model": model, "models": models,
			"api_mode": endpointMode(entry), "context_length": entry.M["context_length"],
			"discover_models": entry.M["discover_models"] != false, "has_api_key": preview != nil,
			"api_key_preview": preview, "is_current": selected, "source": source}
		if source == "direct-config" {
			rows = append([]map[string]any{row}, rows...)
		} else {
			rows = append(rows, row)
		}
		hasActive = hasActive || selected
		seen[id] = true
	}
	if entries, ok := cfg.M["providers"].(*pyval.Map); ok {
		for _, id := range entries.Keys {
			m, _ := entries.M[id].(*pyval.Map)
			add(m, id, endpointString(m, "name"), endpointString(m, "base_url", "url", "api"), "providers", endpointSelected(active, id, m))
		}
	}
	if legacy, ok := cfg.M["custom_providers"].([]any); ok {
		for _, raw := range legacy {
			m, _ := raw.(*pyval.Map)
			name, url := endpointString(m, "name"), endpointString(m, "base_url", "url", "api")
			if name != "" {
				add(m, endpointSlug(name), name, url, "custom_providers", bare && strings.TrimRight(base, "/") == strings.TrimRight(url, "/"))
			}
		}
	}
	if bare && !hasActive && !seen["custom"] {
		add(active, "custom", "Custom", base, "direct-config", true)
	}
	return map[string]any{"endpoints": rows, "current": map[string]string{"provider": provider, "model": current, "base_url": base}}
}

// Resolve stored keys first, including mixed-case IDs with literal dots.
// Legacy list entries move into providers only as part of a successful write.
func lookupDashboardEndpoint(cfg *pyval.Map, id string) (string, *pyval.Map, bool) {
	key := endpointSlug(id)
	for _, candidate := range []string{id, key} {
		if m, ok := cfgGet(cfg, "providers", candidate).(*pyval.Map); ok {
			return candidate, m, false
		}
	}
	legacy, _ := cfg.M["custom_providers"].([]any)
	for i, raw := range legacy {
		entry, ok := raw.(*pyval.Map)
		if !ok || endpointSlug(endpointString(entry, "name")) != key {
			continue
		}
		cfg.Set("custom_providers", slices.Delete(legacy, i, i+1))
		return key, entry, true
	}
	return key, nil, false
}

func endpointSection(cfg *pyval.Map, name string) *pyval.Map {
	section, ok := cfg.M[name].(*pyval.Map)
	if !ok {
		section = pyval.NewMap()
		cfg.Set(name, section)
	}
	return section
}

func activateEndpoint(cfg *pyval.Map, id string, entry *pyval.Map) (string, bool) {
	models := endpointModels(entry)
	base := endpointString(entry, "base_url", "api")
	if len(models) == 0 || base == "" {
		return "", false
	}
	target := endpointSection(cfg, "model")
	for _, k := range []string{"api_key", "api", "key_env", "api_key_env", "api_mode", "key_cmd", "extra_headers"} {
		target.Delete(k)
	}
	target.Set("provider", id)
	target.Set("base_url", base)
	target.Set("default", models[0])
	mode := endpointMode(entry)
	if mode == "" {
		mode = dashboardAutoMode(base)
	}
	target.Set("api_mode", mode)
	if key := endpointString(entry, "key_env"); key != "" {
		target.Set("key_env", key)
	} else if key := endpointString(entry, "api_key"); key != "" {
		target.Set("api_key", key)
	}
	return models[0], true
}

func (s *Server) handleCustomEndpoint(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	scope, ok := dashboardRequestScope(w, r, nil)
	if !ok {
		return
	}
	id := r.PathValue("endpoint_id")
	var body *pyval.Map
	if r.Method == http.MethodPost && id == "" {
		body, ok = dashboardRequest(w, r)
		if !ok || !validateEndpointForm(w, body) {
			return
		}
	}
	path := filepath.Join(scope.Home, "config.yaml")
	dashboardConfigLock.Lock()
	defer dashboardConfigLock.Unlock()
	if !dashboardFileAllowed(path) || !dashboardFileAllowed(filepath.Join(scope.Home, ".env")) {
		configWriteFailure(w)
		return
	}
	cfg, err := config.LoadUser(path)
	if err != nil {
		configWriteFailure(w)
		return
	}
	cfg = config.Canonicalize(cfg)
	if r.Method == http.MethodGet {
		writeJSON(w, 200, customEndpointRows(cfg))
		return
	}
	var reply map[string]any
	var change endpointSecretChange
	if body != nil {
		key, secret, ok := upsertDashboardEndpoint(w, scope.Home, cfg, body)
		if !ok {
			return
		}
		change = secret
		reply = customEndpointRows(cfg)
		reply["id"] = key
	} else {
		key, entry, legacy := lookupDashboardEndpoint(cfg, id)
		if entry == nil {
			writeJSON(w, 404, map[string]string{"detail": "custom endpoint not found"})
			return
		}
		if r.Method == http.MethodDelete {
			if !legacy {
				endpointSection(cfg, "providers").Delete(key)
			}
			model, _ := cfg.M["model"].(*pyval.Map)
			if endpointSelected(model, key, entry) {
				for _, field := range []string{"provider", "base_url", "api_key", "key_env"} {
					model.Delete(field)
				}
			}
			envKey := endpointEnvName(key, entry)
			if legacy {
				envKey = "HERMES_CUSTOM_" + strings.ToUpper(strings.ReplaceAll(key, "-", "_")) + "_API_KEY"
			}
			if !endpointReferenced(cfg, envKey, nil, "") {
				change = endpointSecretChange{key: envKey, remove: true}
			}
			reply = customEndpointRows(cfg)
		} else {
			if legacy {
				endpointSection(cfg, "providers").Set(key, entry)
			}
			model, ok := activateEndpoint(cfg, key, entry)
			if !ok {
				writeJSON(w, 400, map[string]string{"detail": "custom endpoint is incomplete"})
				return
			}
			reply = map[string]any{"provider": key, "model": model}
		}
	}
	if !change.commit(w, scope.Home, cfg) {
		return
	}
	reply["ok"] = true
	writeJSON(w, 200, reply)
}
