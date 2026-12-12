package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/modelpicker"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func (s *Server) registerModelRoutes(mux *http.ServeMux) {
	for _, path := range []string{"info", "options", "auxiliary", "recommended-default", "moa"} {
		mux.HandleFunc("GET /api/model/"+path, s.readDashboardModels)
	}
	mux.HandleFunc("POST /api/model/set", s.setDashboardModel)
	mux.HandleFunc("PUT /api/model/moa", s.setDashboardMoA)
	mux.HandleFunc("PUT /api/profiles/{name}/model", s.setDashboardProfileModel)
}

func (s *Server) readDashboardModels(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	scope, ok := dashboardRequestScope(w, r, nil)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	opt := modelpicker.Options{}
	q := r.URL.Query()
	if r.URL.Path == "/api/model/options" {
		for key, dst := range map[string]*bool{"include_unconfigured": &opt.IncludeUnconfigured, "explicit_only": &opt.ExplicitOnly, "refresh": &opt.Refresh} {
			if !q.Has(key) {
				continue
			}
			value, err := parseFastAPIBool(q.Get(key))
			if err != nil {
				writeJSON(w, 422, fastapiBoolParse(key, q.Get(key)))
				return
			}
			*dst = value
		}
	}
	inv, err := modelpicker.Load(scope.Home, opt)
	if err != nil {
		configWriteFailure(w)
		return
	}
	switch r.URL.Path {
	case "/api/model/options":
		writeJSON(w, 200, inv.Payload(opt))
	case "/api/model/info":
		writeJSON(w, 200, inv.Info())
	case "/api/model/auxiliary":
		writeJSON(w, 200, inv.Auxiliary())
	case "/api/model/recommended-default":
		writeJSON(w, 200, inv.Recommended(q.Get("provider")))
	case "/api/model/moa":
		result := config.NormalizeMoaConfig(inv.Config.M["moa"])
		writeJSON(w, 200, json.RawMessage(pyval.JSONDumps(result)))
	}
}

func (s *Server) setDashboardProfileModel(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	scope, status, failure := resolveDashboardProfile(r.PathValue("name"), false)
	if failure != nil {
		writeJSON(w, status, failure)
		return
	}
	form, ok := dashboardRequest(w, r)
	if !ok {
		return
	}
	slug, ok := dashboardString(w, form, "provider")
	if !ok {
		return
	}
	model, ok := dashboardString(w, form, "model")
	if !ok {
		return
	}
	slug, model = strings.TrimSpace(slug), strings.TrimSpace(model)
	if slug == "" || model == "" {
		writeJSON(w, 400, map[string]string{"detail": "provider and model are required"})
		return
	}
	if err := modelpicker.WriteProfileModel(scope.Home, slug, model, "", ""); err != nil {
		writeJSON(w, 400, map[string]string{"detail": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "provider": slug, "model": model})
}

func dashboardModelConfig(w http.ResponseWriter, root string) *pyval.Map {
	path := filepath.Join(root, "config.yaml")
	if home.Managed(root) {
		writeJSON(w, 403, map[string]string{"detail": "Profile configuration is read-only."})
		return nil
	}
	if !dashboardFileAllowed(path) || !dashboardFileAllowed(filepath.Join(root, ".env")) {
		configWriteFailure(w)
		return nil
	}
	cfg, err := config.LoadUser(path)
	if err != nil {
		configWriteFailure(w)
		return nil
	}
	return config.Canonicalize(cfg)
}

func dashboardMoaSlotProblem(value any) string {
	slot, _ := value.(*pyval.Map)
	provider, model := endpointString(slot, "provider"), endpointString(slot, "model")
	switch {
	case provider == "" && model == "":
		return "provider and model are required"
	case provider == "":
		return "provider is required"
	case model == "":
		return fmt.Sprintf("model is required (provider '%s' has no model selected)", provider)
	case strings.EqualFold(provider, "moa"):
		return "the Mixture of Agents provider cannot be used inside a preset (recursive MoA)"
	}
	return ""
}

func checkedDashboardMoa(w http.ResponseWriter, body *pyval.Map) (*pyval.Map, bool) {
	presets, _ := body.M["presets"].(*pyval.Map)
	legacy := presets == nil || len(presets.Keys) == 0
	if legacy {
		presets = pyval.NewMap()
		presets.Set("default", body)
	}
	var problems []string
	for _, name := range presets.Keys {
		raw, _ := presets.M[name].(*pyval.Map)
		if raw == nil {
			problems = append(problems, fmt.Sprintf("preset '%s': must be an object", name))
			continue
		}
		if timeout := raw.M["reference_timeout"]; timeout != nil && timeout != "" {
			valid := false
			switch n := timeout.(type) {
			case float64:
				valid = n > 0
			case int64:
				valid = n > 0
			}
			if !valid {
				invalidDashboardField(w, "reference_timeout", "value_error", "reference_timeout must be a finite positive number")
				return nil, false
			}
		}
		if policy, ok := raw.Get("degraded_reference_policy"); ok && policy != "silent" && policy != "loud" {
			invalidDashboardField(w, "degraded_reference_policy", "literal_error", "Input should be 'loud' or 'silent'")
			return nil, false
		}
		refs, _ := raw.M["reference_models"].([]any)
		complete := false
		for j, item := range refs {
			if issue := dashboardMoaSlotProblem(item); issue != "" {
				problems = append(problems, fmt.Sprintf("preset '%s' reference %d: %s", name, j+1, issue))
			} else {
				complete = true
			}
		}
		if !complete {
			problems = append(problems, fmt.Sprintf("preset '%s': needs at least one complete reference model", name))
		}
		if issue := dashboardMoaSlotProblem(raw.M["aggregator"]); issue != "" {
			problems = append(problems, fmt.Sprintf("preset '%s' aggregator: %s", name, issue))
		}
	}
	if len(problems) > 0 {
		writeJSON(w, 422, map[string]string{"detail": "Invalid MoA config: " + strings.Join(problems, "; ")})
		return nil, false
	}
	body.Delete("privacy_filter")
	return body, legacy
}

func (s *Server) setDashboardMoA(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	body, ok := dashboardRequest(w, r)
	if !ok {
		return
	}
	scope, ok := dashboardRequestScope(w, r, body)
	if !ok {
		return
	}
	raw, legacy := checkedDashboardMoa(w, body)
	if raw == nil {
		return
	}
	dashboardConfigLock.Lock()
	defer dashboardConfigLock.Unlock()
	cfg := dashboardModelConfig(w, scope.Home)
	if cfg == nil {
		return
	}
	old, _ := cfg.M["moa"].(*pyval.Map)
	if old != nil {
		if v, ok := old.Get("privacy_filter"); ok {
			raw.Set("privacy_filter", v)
		}
	}
	normalized := config.NormalizeMoaConfig(raw)
	presets, _ := normalized.M["presets"].(*pyval.Map)
	existing, _ := cfgGet(old, "presets").(*pyval.Map)
	if legacy && existing != nil {
		if name := endpointString(old, "default_preset"); existing.M[name] != nil {
			key := endpointString(normalized, "default_preset")
			value := presets.M[key]
			presets.Delete(key)
			presets.Set(name, value)
			normalized.Set("default_preset", name)
		}
		if name := endpointString(old, "active_preset"); existing.M[name] != nil {
			normalized.Set("active_preset", name)
		}
	}
	stored := normalized
	if old != nil {
		stored = config.DeepMerge(old, normalized)
		if !legacy {
			all, _ := stored.M["presets"].(*pyval.Map)
			selected := pyval.NewMap()
			for _, name := range presets.Keys {
				selected.Set(name, all.M[name])
			}
			stored.Set("presets", selected)
		}
	}
	cfg.Set("moa", stored)
	if err := config.SaveWebConfig(filepath.Join(scope.Home, "config.yaml"), cfg, false); err != nil {
		configWriteFailure(w)
		return
	}
	normalized.Set("ok", true)
	writeJSON(w, 200, json.RawMessage(pyval.JSONDumps(normalized)))
}
