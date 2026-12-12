package server

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/plugins"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

var memoryProviderName = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$")
var memoryModuleName = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]*$")

func (s *Server) registerMemoryRoutes(mux *http.ServeMux) {
	for _, route := range []string{
		"GET /api/memory", "PUT /api/memory/provider", "POST /api/memory/reset",
		"GET /api/memory/providers/{name}/config", "PUT /api/memory/providers/{name}/config",
		"POST /api/memory/providers/{name}/setup", "GET /api/memory/providers/{name}/oauth/status",
		"POST /api/memory/providers/{name}/oauth/start",
	} {
		mux.HandleFunc(route, s.handleDashboardMemory)
	}
}

func memorySetupInfo(p plugins.MemoryCandidate) map[string]any {
	dependencies := memoryList(p.Manifest["pip_dependencies"])
	external := []map[string]string{}
	ready := len(dependencies) == 0
	if externalDeps, ok := p.Manifest["external_dependencies"].([]any); ok {
		for _, raw := range externalDeps {
			dep, _ := raw.(map[string]any)
			row := map[string]string{}
			for _, k := range []string{"name", "install", "check"} {
				row[k] = strings.TrimSpace(memoryText(dep[k]))
			}
			if row["install"] != "" || row["check"] != "" {
				ready = false
			} else if row["name"] == "" {
				continue
			}
			external = append(external, row)
		}
	}
	return map[string]any{"pip_dependencies": dependencies, "python_dependencies_declared": len(dependencies) > 0,
		"external_dependencies": external, "required_env": memoryList(p.Manifest["requires_env"]), "dependencies_installed": ready}
}

func memoryStatus(root string, cfg *pyval.Map, p plugins.MemoryCandidate, missing bool) map[string]any {
	setup := memorySetupInfo(p)
	available := !p.Disabled && !p.DynamicSchema && p.Ready != nil && *p.Ready
	description := memoryText(p.Manifest["description"])
	configured := !missing && !p.DynamicSchema && readMemorySchema(root, cfg, p).configured()
	status := "ready"
	switch {
	case missing:
		status = "missing"
		description = "Configured provider was not found."
	case p.Disabled || p.DynamicSchema || setup["dependencies_installed"] != true:
		status = "unavailable"
	case !configured || !available && len(p.Fields) > 0:
		status = "needs_config"
	case !available:
		status = "unavailable"
	}
	return map[string]any{"name": p.Name, "description": description, "status": status, "available": available, "configured": configured, "setup": setup}
}

func memoryRequireReady(w http.ResponseWriter, name, root string, cfg *pyval.Map, p plugins.MemoryCandidate) bool {
	if name == "" {
		return true
	}
	missing := p.Name == ""
	if missing {
		if normalizeMemoryProviderName(cfgGet(cfg, "memory", "provider")) != name {
			dashboardFailure(w, 400, fmt.Sprintf("Unknown memory provider '%s'.", name))
			return false
		}
		p.Name = name
	}
	status := memoryStatus(root, cfg, p, missing)["status"].(string)
	if status != "ready" {
		dashboardFailure(w, 400, fmt.Sprintf("Memory provider '%s' is not ready (%s). Configure it in the dashboard first.", name, strings.ReplaceAll(status, "_", " ")))
		return false
	}
	return true
}

func dashboardMemoryStatus(w http.ResponseWriter, root string, cfg *pyval.Map, candidates map[string]plugins.MemoryCandidate) {
	active := normalizeMemoryProviderName(cfgGet(cfg, "memory", "provider"))
	providers := []map[string]any{}
	for _, candidate := range candidates {
		providers = append(providers, memoryStatus(root, cfg, candidate, false))
	}
	if _, found := candidates[active]; active != "" && !found {
		providers = append(providers, memoryStatus(root, cfg, plugins.MemoryCandidate{Name: active}, true))
	}
	sort.Slice(providers, func(i, j int) bool { return providers[i]["name"].(string) < providers[j]["name"].(string) })
	sizes := map[string]int64{"memory": 0, "user": 0}
	if st, err := os.Lstat(filepath.Join(root, "memories")); err == nil && st.IsDir() {
		for key := range sizes {
			file := filepath.Join(root, "memories", strings.ToUpper(key)+".md")
			if info, err := os.Lstat(file); err == nil && info.Mode().IsRegular() {
				sizes[key] = info.Size()
			}
		}
	}
	writeJSON(w, 200, map[string]any{"active": active, "providers": providers, "builtin_files": sizes})
}

// Open only the chosen profile and validate the entire deletion set before
// unlinking. A symlink in either slot must not result in a half-reset.
func resetMemoryFiles(root, target string) ([]string, error) {
	deleted := []string{}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	st, err := dir.Lstat("memories")
	if os.IsNotExist(err) {
		return deleted, nil
	}
	if err != nil || !st.IsDir() {
		return nil, os.ErrPermission
	}
	mem, err := dir.OpenRoot("memories")
	if err != nil {
		return nil, err
	}
	defer mem.Close()
	for _, key := range []string{"memory", "user"} {
		if target != "all" && target != key {
			continue
		}
		file := strings.ToUpper(key) + ".md"
		st, err := mem.Lstat(file)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !st.Mode().IsRegular() {
			return nil, os.ErrPermission
		}
		deleted = append(deleted, file)
	}
	for _, file := range deleted {
		if err := mem.Remove(file); err != nil {
			return nil, err
		}
	}
	return deleted, nil
}

func dashboardMemoryReset(w http.ResponseWriter, r *http.Request, root string, body *pyval.Map) {
	target := "all"
	if _, present := body.Get("target"); present {
		v, ok := dashboardString(w, body, "target")
		if !ok {
			return
		}
		if v != "" {
			target = strings.ToLower(strings.TrimSpace(v))
		}
	}
	if target != "all" && target != "memory" && target != "user" {
		dashboardFailure(w, 400, "target must be all, memory, or user")
		return
	}
	if strings.TrimSpace(r.URL.Query().Get("profile")) == "" {
		scopes, _, _ := dashboardTargets("all")
		if len(scopes) > 1 {
			dashboardFailure(w, 400, "POST /api/memory/reset requires an explicit profile: this backend serves several profiles, so an unnamed target would act on the wrong profile's data.")
			return
		}
	}
	deleted, err := resetMemoryFiles(root, target)
	if err != nil {
		dashboardFailure(w, 500, "Could not delete memory files.")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "deleted": deleted})
}

func memorySetupResult(root string, cfg *pyval.Map, p plugins.MemoryCandidate) map[string]any {
	status := memoryStatus(root, cfg, p, false)
	ready := memorySetupInfo(p)["dependencies_installed"] == true
	step := map[string]any{"kind": "setup", "name": p.Name, "command": "", "returncode": nil, "status": "no_declared_steps", "stdout": "", "stderr": ""}
	if !ready {
		step["status"] = "failed"
		step["stderr"] = "Installing external memory provider dependencies is not supported by this dashboard."
	}
	return map[string]any{"ok": ready, "provider": p.Name, "results": []any{step}, "status": status}
}

func dashboardMemorySchema(w http.ResponseWriter, root, name string, cfg *pyval.Map, p plugins.MemoryCandidate, declared bool) {
	payload := map[string]any{"name": name, "label": name, "fields": []any{}}
	if declared {
		payload["docs_url"] = ""
	} else {
		payload["setup"] = memorySetupInfo(p)
		if p.Name != "" {
			payload["label"] = memoryTitle(strings.NewReplacer("_", " ", "-", " ").Replace(name))
			payload["fields"] = readMemorySchema(root, cfg, p).publicFields()
		}
	}
	writeJSON(w, 200, payload)
}

func (s *Server) handleDashboardMemory(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	scope, ok := dashboardRequestScope(w, r, nil)
	if !ok {
		return
	}
	root, name := scope.Home, r.PathValue("name")
	if strings.Contains(r.Pattern, "/oauth/") {
		if !memoryModuleName.MatchString(name) {
			dashboardFailure(w, 404, "unknown memory provider "+pyval.Repr(name))
		} else {
			dashboardFailure(w, 404, name+" does not support OAuth connect")
		}
		return
	}
	unknown := func() { dashboardFailure(w, 404, "Unknown memory provider: "+name) }
	if name != "" && !memoryProviderName.MatchString(name) {
		unknown()
		return
	}
	var body *pyval.Map
	read := r.Method == http.MethodGet || r.Method == http.MethodHead
	if !read {
		body, ok = dashboardRequest(w, r)
		if !ok {
			return
		}
		dashboardConfigLock.Lock()
		defer dashboardConfigLock.Unlock()
		if r.URL.Path == "/api/memory/reset" {
			dashboardMemoryReset(w, r, root, body)
			return
		}
	}
	var cfg *pyval.Map
	if read {
		path := filepath.Join(root, "config.yaml")
		if !dashboardFileAllowed(path) || !dashboardFileAllowed(filepath.Join(root, ".env")) {
			configWriteFailure(w)
			return
		}
		var err error
		cfg, err = config.LoadUser(path)
		if err != nil {
			configWriteFailure(w)
			return
		}
	} else {
		cfg = dashboardModelConfig(w, root)
		if cfg == nil {
			return
		}
	}
	candidates := map[string]plugins.MemoryCandidate{}
	for _, candidate := range plugins.MemoryCandidates(root) {
		if memoryProviderName.MatchString(candidate.Name) {
			candidates[candidate.Name] = candidate
		}
	}
	provider := candidates[name]
	declared := r.URL.Query().Get("surface") == "declared" && strings.HasSuffix(r.Pattern, "/config")
	if read {
		if name == "" {
			dashboardMemoryStatus(w, root, cfg, candidates)
		} else {
			dashboardMemorySchema(w, root, name, cfg, provider, declared)
		}
		return
	}
	if name == "" {
		v, ok := dashboardString(w, body, "provider")
		if !ok {
			return
		}
		name = normalizeMemoryProviderName(v)
		provider = candidates[name]
	} else {
		if declared || provider.Name == "" {
			unknown()
			return
		}
		if provider.DynamicSchema || provider.Disabled || name == "provider" {
			dashboardFailure(w, 400, "Memory provider configuration is not available.")
			return
		}
		values := pyval.NewMap()
		if raw, present := body.Get("values"); present {
			values, ok = raw.(*pyval.Map)
			if !ok {
				invalidDashboardField(w, "values", "dict_type", "Input should be a valid dictionary")
				return
			}
		}
		setup := r.Method == http.MethodPost
		if !setup || len(values.M) > 0 {
			schema := readMemorySchema(root, cfg, provider)
			dest := endpointSection(endpointSection(cfg, "memory"), name)
			changes, err := schema.prepare(values, dest)
			if err != nil {
				dashboardFailure(w, 400, err.Error())
				return
			}
			if !commitEndpointChanges(w, root, cfg, changes) {
				return
			}
		}
		if setup {
			writeJSON(w, 200, memorySetupResult(root, cfg, provider))
			return
		}
	}
	if !memoryRequireReady(w, name, root, cfg, provider) {
		return
	}
	endpointSection(cfg, "memory").Set("provider", name)
	if commitEndpointChanges(w, root, cfg, nil) {
		writeJSON(w, 200, map[string]any{"ok": true, "active": name})
	}
}
