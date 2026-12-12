package server

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/modelpicker"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

var endpointEnvSlug = regexp.MustCompile("[^A-Z0-9]+")

func modelAddressKey(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return "HERMES_MODEL_API_KEY"
	}
	identity := strings.ToLower(u.Hostname())
	port := u.Port()
	if port != "" {
		identity += "_" + port
	} else if u.Scheme == "https" {
		port = "443"
	} else {
		port = "80"
	}
	if path := strings.Trim(u.EscapedPath(), "/"); path != "" && !strings.EqualFold(path, "v1") {
		identity += "_" + path
	}
	canonical := u.Scheme + "://" + strings.ToLower(u.Hostname()) + ":" + port + strings.TrimRight(u.EscapedPath(), "/")
	digest := sha256.Sum256([]byte(canonical))
	slug := strings.Trim(endpointEnvSlug.ReplaceAllString(strings.ToUpper(identity), "_"), "_")
	return fmt.Sprintf("HERMES_CUSTOM_%s_%X_API_KEY", slug, digest[:4])
}

func (s *Server) setDashboardModel(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	form, ok := dashboardRequest(w, r)
	if !ok {
		return
	}
	for _, key := range []string{"scope", "provider", "model", "task", "base_url", "api_key"} {
		if _, present := form.Get(key); !present && key != "scope" && key != "provider" && key != "model" {
			continue
		}
		if _, ok := dashboardString(w, form, key); !ok {
			return
		}
	}
	op := strings.ToLower(endpointString(form, "scope"))
	slug, model := endpointString(form, "provider"), endpointString(form, "model")
	base, secret := endpointString(form, "base_url"), endpointString(form, "api_key")
	if op != "main" && op != "auxiliary" {
		writeJSON(w, 400, map[string]string{"detail": "scope must be 'main' or 'auxiliary'"})
		return
	}
	scope, ok := dashboardRequestScope(w, r, form)
	if !ok {
		return
	}
	if base != "" {
		u, err := url.Parse(base)
		if err != nil || u.User != nil || u.Hostname() == "" || u.RawQuery != "" || u.Fragment != "" || u.Scheme != "https" && u.Scheme != "http" {
			writeJSON(w, 400, map[string]string{"detail": "Invalid model base URL."})
			return
		}
	}
	if modelpicker.IsPreview(secret) {
		writeJSON(w, 400, map[string]string{"detail": modelpicker.RejectedPreview})
		return
	}
	if form.M["confirm_expensive_model"] != true {
		if warning := modelpicker.SelectionWarning(slug, model, base); warning != "" {
			writeJSON(w, 200, map[string]any{"ok": false, "scope": op, "provider": slug, "model": model, "confirm_required": true, "confirm_message": warning})
			return
		}
	}
	dashboardConfigLock.Lock()
	defer dashboardConfigLock.Unlock()
	cfg := dashboardModelConfig(w, scope.Home)
	if cfg == nil {
		return
	}
	if op == "auxiliary" {
		assignDashboardAuxiliary(w, scope.Home, cfg, form, slug, model, base, secret)
		return
	}
	inv, err := modelpicker.Load(scope.Home, modelpicker.Options{})
	if err != nil {
		configWriteFailure(w)
		return
	}
	route, err := inv.MainSelection(slug, model, base, secret != "")
	if err != nil {
		writeJSON(w, 400, map[string]string{"detail": err.Error()})
		return
	}
	var change endpointSecretChange
	if secret != "" {
		if base != "" && dashboardRouteURL(base) != dashboardRouteURL(route.BaseURL) {
			writeJSON(w, 409, map[string]string{"detail": "The submitted credential belongs to a different endpoint."})
			return
		}
		key := modelAddressKey(route.BaseURL)
		if !config.IsEnvReference(secret) {
			change = endpointSecretChange{key: key, value: secret}
			secret = "${" + key + "}"
		}
		route.KeyRef, route.KeyEnv = secret, ""
	}
	route.Apply(cfg)
	if route.Provider == "custom" && route.BaseURL != "" {
		registerPickedEndpoint(cfg, route)
	}
	stale := []map[string]string{}
	for _, task := range modelpicker.AuxiliaryTasks() {
		row, _ := cfgGet(cfg, "auxiliary", task).(*pyval.Map)
		owner := endpointString(row, "provider")
		if owner == "" || strings.EqualFold(owner, "auto") || strings.EqualFold(owner, "main") || strings.EqualFold(owner, route.Provider) || modelpicker.LocalEndpoint(endpointString(row, "base_url"), owner) {
			continue
		}
		stale = append(stale, map[string]string{"task": task, "provider": owner, "model": endpointString(row, "model")})
	}
	if !change.commit(w, scope.Home, cfg) {
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "scope": "main", "provider": route.Provider, "model": route.Model, "base_url": route.BaseURL, "gateway_tools": []string{}, "stale_aux": stale})
}

func registerPickedEndpoint(cfg *pyval.Map, route modelpicker.MainRoute) {
	rows, _ := cfg.M["custom_providers"].([]any)
	address := dashboardRouteURL(route.BaseURL)
	for _, v := range rows {
		row, _ := v.(*pyval.Map)
		if dashboardRouteURL(endpointString(row, "base_url")) == address {
			return
		}
	}
	if providers, ok := cfg.M["providers"].(*pyval.Map); ok {
		for _, v := range providers.M {
			row, _ := v.(*pyval.Map)
			if dashboardRouteURL(endpointString(row, "base_url")) == address {
				return
			}
		}
	}
	if cfg.M["custom_providers"] != nil && rows == nil {
		return
	}
	u, _ := url.Parse(route.BaseURL)
	name := u.Host
	if modelpicker.LocalEndpoint(route.BaseURL, "") {
		name = "Local (" + name + ")"
	}
	entry := pyval.NewMap()
	entry.Set("name", name)
	entry.Set("base_url", route.BaseURL)
	entry.Set("model", route.Model)
	if route.KeyRef != "" {
		entry.Set("api_key", route.KeyRef)
	}
	cfg.Set("custom_providers", append(rows, entry))
}

func assignDashboardAuxiliary(w http.ResponseWriter, root string, cfg, form *pyval.Map, slug, model, base, secret string) {
	task := strings.ToLower(endpointString(form, "task"))
	slots := modelpicker.AuxiliaryTasks()
	aux := endpointSection(cfg, "auxiliary")
	raw, set := form.Get("reasoning_effort")
	effort := ""
	if raw != nil {
		effort = strings.ToLower(endpointString(form, "reasoning_effort"))
		const levels = "none, minimal, low, medium, high, xhigh, max, ultra"
		if !slices.Contains(strings.Split(levels, ", "), effort) {
			writeJSON(w, 400, map[string]string{"detail": "reasoning_effort must be one of: " + levels})
			return
		}
	}
	if task == "__reset__" {
		for _, id := range slots {
			row := endpointSection(aux, id)
			modelpicker.ClearEndpointCredentials(row)
			row.Set("provider", "auto")
			row.Set("model", "")
			row.Delete("reasoning_effort")
			row.Delete("base_url")
		}
		if commitEndpointChanges(w, root, cfg, nil) {
			writeJSON(w, 200, map[string]any{"ok": true, "scope": "auxiliary", "reset": true})
		}
		return
	}
	if slug == "" {
		writeJSON(w, 400, map[string]string{"detail": "provider required for auxiliary"})
		return
	}
	if task != "" {
		if !slices.Contains(slots, task) {
			writeJSON(w, 400, map[string]string{"detail": "unknown auxiliary task: " + task})
			return
		}
		slots = []string{task}
	}
	var changes []endpointSecretChange
	for _, id := range slots {
		row := endpointSection(aux, id)
		prev := endpointString(row, "provider")
		same := strings.EqualFold(prev, slug)
		keep := base == "" && (same || strings.EqualFold(slug, "custom"))
		if !same || base != "" && dashboardRouteURL(endpointString(row, "base_url")) != dashboardRouteURL(base) {
			modelpicker.ClearEndpointCredentials(row)
		}
		row.Set("provider", slug)
		row.Set("model", model)
		if base != "" {
			row.Set("base_url", base)
			if secret != "" {
				ref := secret
				if !config.IsEnvReference(secret) {
					key := config.ConfigPathAPIKeyEnv([]string{"auxiliary", id, "api_key"})
					ref = "${" + key + "}"
					changes = append(changes, endpointSecretChange{key: key, value: secret})
				}
				row.Set("api_key", ref)
			}
		} else if !keep {
			row.Delete("base_url")
		}
		if set {
			if effort == "" && cfgGet(config.Defaults(), "auxiliary", id, "reasoning_effort") == nil {
				row.Delete("reasoning_effort")
			} else {
				row.Set("reasoning_effort", effort)
			}
		}
	}
	if !commitEndpointChanges(w, root, cfg, changes) {
		return
	}
	result := map[string]any{"ok": true, "scope": "auxiliary", "tasks": slots, "provider": slug, "model": model}
	if set {
		if raw == nil {
			result["reasoning_effort"] = nil
		} else {
			result["reasoning_effort"] = effort
		}
	}
	writeJSON(w, 200, result)
}
