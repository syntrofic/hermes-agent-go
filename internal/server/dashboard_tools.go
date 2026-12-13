package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/computeruse"
	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/modelpicker"
	"github.com/syntrofic/hermes-agent-go/internal/nous"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/toolsets"
)

// ToolProbes are local readiness checks. They follow the selected profile's
// home and can be replaced by tests without consulting host-wide credentials.
type ToolProbes struct {
	Installed   func(home, key string) bool
	PostSetup   func(home, key string) string
	Account     func(home string) (*nous.AccountInfo, error)
	Run         func(timeout time.Duration, path string, env map[string]string, args ...string) (string, int)
	LookPath    func(string) (string, error)
	ComputerUse func(home, backend string) map[string]any
}

type dashboardTools struct {
	dashboardScope
	cfg, auth *pyval.Map
	env       map[string]string
	view      *toolsets.View
	probes    ToolProbes
	args      []string
	account   *nous.AccountInfo
}

func (s *Server) registerTools(mux *http.ServeMux) {
	for pattern, op := range map[string]string{
		"GET /api/tools/toolsets":                        "list",
		"PUT /api/tools/toolsets/{name}":                 "toggle",
		"GET /api/tools/toolsets/{name}/config":          "config",
		"GET /api/tools/toolsets/{name}/models":          "models",
		"PUT /api/tools/toolsets/{name}/model":           "model",
		"PUT /api/tools/toolsets/{name}/provider":        "provider",
		"PUT /api/tools/toolsets/{name}/env":             "env",
		"POST /api/tools/toolsets/{name}/post-setup":     "post-setup",
		"GET /api/tools/terminal/backends":               "backends",
		"PUT /api/tools/terminal/backend":                "backend",
		"GET /api/tools/computer-use/status":             "computer",
		"POST /api/tools/computer-use/permissions/grant": "grant",
	} {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if !s.allowLocalAdmin(w, r, "Tool", false) {
				return
			}
			body := pyval.NewMap()
			if r.Method == http.MethodPut || op == "post-setup" {
				var ok bool
				body, ok = dashboardRequest(w, r)
				if !ok {
					return
				}
			}
			scope, ok := dashboardRequestScope(w, r, body)
			if !ok {
				return
			}
			// Serialize the complete read-modify-write transaction. Actions that
			// run externally are started only after the config lock is released.
			if r.Method == http.MethodPut {
				dashboardConfigLock.Lock()
			}
			var after func()
			func() {
				if r.Method == http.MethodPut {
					defer dashboardConfigLock.Unlock()
				}
				for _, key := range []string{"config.yaml", ".env", "auth.json"} {
					if !dashboardFileAllowed(filepath.Join(scope.Home, key)) {
						configWriteFailure(w)
						return
					}
				}
				cfg, err := config.LoadForProfileEdit(filepath.Join(scope.Home, "config.yaml"))
				if err != nil {
					configWriteFailure(w)
					return
				}
				auth, _ := oauth.LoadFile(filepath.Join(scope.Home, "auth.json"))
				account := &nous.AccountInfo{}
				if hasDashboardProviderToken(auth, "nous") {
					if s.toolProbes.Account != nil {
						account, _ = s.toolProbes.Account(scope.Home)
					} else {
						account, _ = nous.LoadAccountForProfile(r.Context(), nous.AccountOptions{Home: scope.Home, Root: dashboardProfilesRoot(), Env: dashboardToolEnv(scope.Home)})
					}
					if account == nil {
						account = &nous.AccountInfo{}
					}
				}
				t := dashboardTools{
					dashboardScope: scope,
					cfg:            cfg,
					auth:           auth,
					env:            dashboardToolEnv(scope.Home),
					account:        account,
					view:           toolsets.NewView(cfg),
					probes:         s.toolProbes,
				}
				profile, _ := cfgGet(body, "profile").(string)
				if profile == "" {
					profile = r.URL.Query().Get("profile")
				}
				if !isCurrentProfileQuery(profile) {
					t.args = []string{"-p", scope.Name}
				}
				name := r.PathValue("name")
				if name != "" && op != "model" && op != "models" && !slices.ContainsFunc(t.view.EffectiveConfigurable(), func(row [3]string) bool { return row[0] == name }) {
					toolBadRequest(w, "Unknown toolset: "+name)
					return
				}
				switch op {
				case "list":
					writeJSON(w, http.StatusOK, t.toolsets())
				case "config":
					writeJSON(w, http.StatusOK, t.providerPanel(name))
				case "models":
					writeJSON(w, http.StatusOK, t.modelPanel(name, r.URL.Query().Get("provider")))
				case "model":
					t.saveModel(w, body, name)
				case "provider":
					t.saveProvider(w, body, name)
				case "env":
					t.saveToolEnv(w, body, name)
				case "backends":
					writeJSON(w, http.StatusOK, t.terminalBackends(r.Context()))
				case "backend":
					t.saveBackend(w, body)
				case "computer":
					writeJSON(w, http.StatusOK, t.computerStatus())
				case "grant":
					if runtime.GOOS != "darwin" {
						toolBadRequest(w, "Computer Use permission grants are a macOS concept.")
						return
					}
					s.startToolAction(w, t, "computer-use-grant", "", []string{"computer-use", "permissions", "grant"})
				case "post-setup":
					key, valid := dashboardString(w, body, "key")
					if !valid {
						return
					}
					if !slices.Contains(toolsets.Catalog.Keys, key) {
						toolBadRequest(w, "Unknown post-setup key: "+key)
						return
					}
					s.startToolAction(w, t, "tools-post-setup", key, []string{"tools", "post-setup", key})
				case "toggle":
					enabled, ok := body.M["enabled"].(bool)
					if !ok {
						invalidDashboardField(w, "enabled", "bool_type", "Input should be a valid boolean")
						return
					}
					platform := dashboardToolPlatform(name)
					if slices.Contains(toolsets.Data.ConfigOnly, name) {
						t.set(name, "enabled", enabled)
					} else {
						selection := t.view.PlatformTools(cfg, platform, false)
						if enabled {
							selection[name] = true
						} else {
							delete(selection, name)
						}
						t.view.SavePlatformTools(cfg, platform, selection)
					}
					if !t.persist(w) {
						return
					}
					after = func() {
						var setup any
						if enabled && !slices.Contains(toolsets.Data.ConfigOnly, name) {
							if key := t.pendingPostSetup(name); key != "" {
								if _, err := s.gatewayActions.spawn("action-tools-post-setup", append(t.args, "tools", "post-setup", key)); err == nil {
									setup = key
								}
							}
						}
						writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": name, "platform": platform, "enabled": enabled, "post_setup_started": setup})
					}
				}
			}()
			if after != nil {
				after()
			}
		})
	}
}

func toolBadRequest(w http.ResponseWriter, detail string) {
	writeJSON(w, http.StatusBadRequest, map[string]string{"detail": detail})
}

func (s *Server) startToolAction(w http.ResponseWriter, t dashboardTools, action, key string, args []string) {
	pid, err := s.gatewayActions.spawn("action-"+action, append(t.args, args...))
	if err != nil {
		prefix := "Failed to run post-setup"
		if key == "" {
			prefix = "Failed to request permissions"
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": prefix + ": " + err.Error()})
		return
	}
	out := map[string]any{"ok": true, "pid": pid, "name": action}
	if key != "" {
		out["key"] = key
	}
	writeJSON(w, http.StatusOK, out)
}

func (t dashboardTools) persist(w http.ResponseWriter) bool {
	if err := config.SaveWebConfig(filepath.Join(t.Home, "config.yaml"), t.cfg, false); err != nil {
		configWriteFailure(w)
		return false
	}
	return true
}

func (t dashboardTools) set(group, key string, value any) {
	section := endpointSection(t.cfg, group)
	section.Set(key, value)
}

func (t dashboardTools) str(keys ...string) string {
	v, _ := config.GetNested(t.cfg, keys)
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func (t dashboardTools) hasToken(provider string) bool {
	return hasDashboardProviderToken(t.auth, provider)
}

func hasDashboardProviderToken(auth *pyval.Map, provider string) bool {
	if auth == nil {
		return false
	}
	for _, keys := range [][]string{{"providers", provider, "access_token"}, {"providers", provider, "tokens", "access_token"}} {
		v, _ := config.GetNested(auth, keys)
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			return true
		}
	}
	list, _ := config.GetNested(auth, []string{"credential_pool", provider})
	rows, _ := list.([]any)
	for _, raw := range rows {
		if m, ok := raw.(*pyval.Map); ok && endpointString(m, "access_token") != "" {
			return true
		}
	}
	return false
}

func dashboardToolPlatform(name string) string {
	allowed := toolsets.Data.Restrictions[name]
	if len(allowed) == 0 || slices.Contains(allowed, "cli") {
		return "cli"
	}
	return slices.Min(allowed)
}

func toolGUILabel(label string) string {
	label = strings.TrimSpace(label)
	fields := strings.Fields(label)
	if len(fields) < 2 {
		return label
	}
	for _, ch := range fields[0] {
		if ch <= 127 && (ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9') {
			return label
		}
	}
	return strings.TrimSpace(strings.TrimPrefix(label, fields[0]))
}

func (t dashboardTools) providers(name string) []toolsets.Provider {
	cat, ok := toolsets.Catalog.Categories[name]
	if !ok {
		return nil
	}
	out := make([]toolsets.Provider, 0, len(cat.Providers))
	for _, p := range cat.Providers {
		if p.RequiresNous && p.Managed == "" {
			continue
		}
		out = append(out, p)
	}
	return out
}

func (t dashboardTools) findProvider(name, provider string) toolsets.Provider {
	for _, p := range t.providers(name) {
		if p.Name == provider {
			return p
		}
	}
	return toolsets.Provider{}
}

func (t dashboardTools) toolsets() []map[string]any {
	rows := []map[string]any{}
	platforms := map[string]toolsets.Set{}
	for _, entry := range t.view.EffectiveConfigurable() {
		name := entry[0]
		platform := dashboardToolPlatform(name)
		if platforms[platform] == nil {
			platforms[platform] = t.view.PlatformTools(t.cfg, platform, false)
		}
		enabled := platforms[platform][name]
		if slices.Contains(toolsets.Data.ConfigOnly, name) {
			v, ok := config.GetNested(t.cfg, []string{name, "enabled"})
			enabled = !ok || v == nil || parseOfficialBool(fmt.Sprint(v))
		}
		label := toolsets.Data.Platforms[platform].Label
		if label == "" {
			label = platform
		}
		configured := true
		if providers := t.providers(name); len(providers) > 0 {
			configured = slices.ContainsFunc(providers, t.envReady)
		} else if name == "vision" {
			configured = false
			for _, key := range []string{"OPENROUTER_API_KEY", "OPENAI_API_KEY", "ANTHROPIC_API_KEY", "GOOGLE_API_KEY", "GEMINI_API_KEY"} {
				if t.env[key] != "" {
					configured = true
					break
				}
			}
		} else {
			for _, key := range toolsets.ModelData.Requirements[name] {
				if len(key) > 0 && t.env[key[0]] == "" {
					configured = false
				}
			}
		}
		names := append([]string{}, t.view.Resolve(name).Sorted()...)
		rows = append(rows, map[string]any{
			"name": name, "label": toolGUILabel(entry[1]), "description": entry[2],
			"platform": platform, "platform_label": toolGUILabel(label),
			"enabled": enabled, "available": enabled, "configured": configured, "tools": names,
		})
	}
	return rows
}

func (t dashboardTools) envReady(p toolsets.Provider) bool {
	for _, env := range p.Env {
		if strings.TrimSpace(t.env[env.Key]) == "" {
			return false
		}
	}
	return true
}

func dashboardToolEnv(profileHome string) map[string]string {
	out := dotenv.ParseFile(filepath.Join(profileHome, ".env"))
	if filepath.Clean(profileHome) == filepath.Clean(home.Dir()) {
		// Only the launch profile may inherit process credentials. Named
		// profiles read their own .env and auth store.
		for _, entry := range os.Environ() {
			key, value, ok := strings.Cut(entry, "=")
			if ok && strings.TrimSpace(value) != "" {
				out[key] = value
			}
		}
	}
	return out
}

func (t dashboardTools) saveToolEnv(w http.ResponseWriter, body *pyval.Map, name string) {
	fields, ok := body.M["env"].(*pyval.Map)
	if !ok {
		invalidDashboardField(w, "env", "dict_type", "Input should be a valid dictionary")
		return
	}
	status := map[string]bool{}
	for _, p := range t.providers(name) {
		for _, v := range p.Env {
			status[v.Key] = t.env[v.Key] != ""
		}
	}
	unknown := []string{}
	for _, k := range fields.Keys {
		if _, ok := status[k]; !ok {
			unknown = append(unknown, k)
		}
		if _, ok := fields.M[k].(string); !ok {
			invalidDashboardField(w, "env", "string_type", "Input should be a valid string")
			return
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		toolBadRequest(w, "Unknown env var(s) for toolset "+name+": "+strings.Join(unknown, ", "))
		return
	}
	saved, skipped := []string{}, []string{}
	changes := make([]endpointSecretChange, 0, len(fields.Keys))
	for _, k := range fields.Keys {
		v := strings.TrimSpace(fields.M[k].(string))
		if v == "" {
			skipped = append(skipped, k)
			continue
		}
		if modelpicker.IsPreview(v) {
			toolBadRequest(w, modelpicker.RejectedPreview)
			return
		}
		if strings.ContainsAny(v, "\x00\r\n") {
			toolBadRequest(w, "Invalid single-line credential")
			return
		}
		if err := modelpicker.CheckEnv(t.Home, k, "set"); err != nil {
			toolBadRequest(w, err.Error())
			return
		}
		saved = append(saved, k)
		changes = append(changes, endpointSecretChange{key: k, value: v})
	}
	// Commit all keys in one transaction. A failed config write restores the
	// original .env, avoiding a partially applied credential update.
	if len(changes) > 0 && !commitEndpointChanges(w, t.Home, t.cfg, changes) {
		return
	}
	for _, k := range saved {
		t.env[k] = strings.TrimSpace(fields.M[k].(string))
		status[k] = true
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": name, "saved": saved, "skipped": skipped, "is_set": status})
}

func (t dashboardTools) postSetupStatus(p toolsets.Provider, active bool) string {
	if len(p.Env) > 0 {
		if t.envReady(p) {
			return "ready"
		}
		return "needs_keys"
	}
	if p.RequiresNous || p.Managed != "" {
		if t.managedEntitled(p.Managed) {
			if p.PostSetup != "" {
				if t.installed(p.PostSetup) {
					return "ready"
				}
				return "needs_setup"
			}
			return "ready"
		}
		return "needs_auth"
	}
	if p.PostSetup == "xai_grok" {
		if t.env["XAI_API_KEY"] != "" || t.hasToken("xai-oauth") {
			return "ready"
		}
		return "needs_auth"
	}
	if p.PostSetup == "openai_codex" {
		if t.hasToken("openai-codex") {
			return "ready"
		}
		return "needs_auth"
	}
	if p.PostSetup != "" {
		if t.installed(p.PostSetup) {
			return "ready"
		}
		return "needs_setup"
	}
	if p.Web == "openai-native" {
		if t.hasToken("openai-codex") {
			return "ready"
		}
		return "needs_auth"
	}
	return "ready"
}

func (t dashboardTools) installed(key string) bool {
	if t.probes.Installed != nil {
		return t.probes.Installed(t.Home, key)
	}
	return dashboardToolInstalled(t.Home, key, t.cfg)
}

func (t dashboardTools) postSetupInstalled(key string) bool {
	// Official _POST_SETUP_INSTALLED only tracks cua_driver. Other no-key rows
	// are considered installed unless their own readiness check says otherwise.
	return key != "cua_driver" || t.installed(key)
}

func (t dashboardTools) pendingPostSetup(name string) string {
	if _, ok := toolsets.Catalog.Categories[name]; !ok {
		return ""
	}
	for _, p := range t.providers(name) {
		if p.PostSetup != "" && !t.postSetupInstalled(p.PostSetup) {
			return p.PostSetup
		}
	}
	return ""
}

func (t dashboardTools) managedFeatureActive(p toolsets.Provider) bool {
	if p.Managed == "" {
		return false
	}
	features := nous.GetSubscriptionFeatures(t.cfg, nous.SubscriptionOptions{Account: t.account, Env: t.env})
	for _, feature := range features.Items {
		if feature.Key != p.Managed {
			continue
		}
		if !feature.ManagedByNous {
			return false
		}
		if p.TTS != "" && t.str("tts", "provider") != p.TTS && t.str("tts", "provider") != "nous" {
			return false
		}
		if p.STT != "" && t.str("stt", "provider") != p.STT && t.str("stt", "provider") != "nous" {
			return false
		}
		if p.Browser != "" && t.str("browser", "cloud_provider") != p.Browser && t.str("browser", "cloud_provider") != "nous" {
			return false
		}
		return true
	}
	return false
}

func (t dashboardTools) managedEntitled(feature string) bool {
	account := t.account
	category := map[string]string{
		"web": "firecrawl", "image_gen": "fal", "video_gen": "fal-video",
		"tts": "openai-audio", "stt": "openai-audio", "browser": "browser-use", "modal": "modal",
	}[feature]
	return account.EntitledFor(category)
}

func (t dashboardTools) providerPanel(name string) map[string]any {
	_, hasCategory := toolsets.Catalog.Categories[name]
	providers := []map[string]any{}
	activeProvider := ""
	for _, p := range t.providers(name) {
		active := t.providerActive(name, p)
		if active && activeProvider == "" {
			activeProvider = p.Name
		}
		envVars := []map[string]any{}
		for _, env := range p.Env {
			prompt := env.Prompt
			if prompt == "" {
				prompt = env.Key
			}
			var url any
			if env.URL != "" {
				url = env.URL
			}
			envVars = append(envVars, map[string]any{
				"key": env.Key, "prompt": prompt, "url": url, "default": env.Default,
				"is_set": t.env[env.Key] != "",
			})
		}
		var postSetup, managed any
		if p.PostSetup != "" {
			postSetup = p.PostSetup
		}
		if p.Managed != "" {
			managed = p.Managed
		}
		row := map[string]any{
			"name": p.Name, "badge": p.Badge, "tag": p.Tag, "env_vars": envVars,
			"post_setup": postSetup, "requires_nous_auth": p.RequiresNous,
			"managed_nous_feature": managed, "is_active": active,
			"status": t.postSetupStatus(p, active),
		}
		if name == "web" && p.Web != "" {
			row["web_backend"] = p.Web
			row["capabilities"] = toolsets.ModelData.Web[p.Web]
		}
		if name == "tts" && p.TTS != "" {
			row["tts_provider"] = p.TTS
		}
		providers = append(providers, row)
	}
	out := map[string]any{"name": name, "has_category": hasCategory, "providers": providers, "active_provider": activeProvider}
	if activeProvider == "" {
		out["active_provider"] = nil
	}
	if name == "web" {
		search, extract, _ := t.webServing()
		out["active_search_backend"] = search
		out["active_extract_backend"] = extract
		out["search_via_nous"] = search == "nous"
		out["extract_via_nous"] = extract == "nous"
	}
	return out
}

func (t dashboardTools) webServing() (search, extract, shared string) {
	search = strings.ToLower(t.str("web", "search_backend"))
	extract = strings.ToLower(t.str("web", "extract_backend"))
	shared = strings.ToLower(t.str("web", "backend"))
	if web, _ := t.cfg.M["web"].(*pyval.Map); web != nil && toolsets.Truthy(web.M["use_gateway"]) {
		shared = "nous"
	}
	if search == "" {
		search = shared
	}
	if extract == "" {
		extract = shared
	}
	return
}

func (t dashboardTools) providerActive(name string, p toolsets.Provider) bool {
	if p.Managed != "" {
		return t.managedFeatureActive(p)
	}
	switch name {
	case "tts":
		return t.str("tts", "provider") == p.TTS
	case "stt":
		provider := t.str("stt", "provider")
		if provider == "" {
			provider = "local"
		}
		return provider == p.STT
	case "browser":
		if p.Browser == "" || t.str("browser", "cloud_provider") != p.Browser {
			return false
		}
		if p.Engine != "" {
			engine := strings.ToLower(t.str("browser", "engine"))
			if engine == "" {
				engine = "auto"
			}
			return engine == p.Engine
		}
		return true
	case "web":
		search, extract, shared := t.webServing()
		if p.Web == "" || p.Web != search && p.Web != extract && p.Web != shared {
			return false
		}
		if p.Tier != "" && !t.webTierMatches(p) {
			return false
		}
		if len(p.Env) > 0 && !t.envReady(p) {
			return p.WebPlugin != "" && !t.webSiblingConfigured(p.Web)
		}
		return true
	case "computer_use":
		return t.str("computer_use", "backend") == p.Computer
	case "image_gen", "video_gen":
		plugin := p.Image
		if name == "video_gen" {
			plugin = p.Video
		}
		if plugin != "" {
			return t.str(name, "provider") == plugin && (name == "video_gen" || !toolsets.Truthy(cfgGet(t.cfg, name, "use_gateway")))
		}
		return p.FAL != "" && (t.str(name, "provider") == "" || t.str(name, "provider") == p.FAL) && !toolsets.Truthy(cfgGet(t.cfg, name, "use_gateway"))
	}
	return false
}

func (t dashboardTools) webTierMatches(p toolsets.Provider) bool {
	tiers, _ := cfgGet(t.cfg, "web", "provider_tier").(*pyval.Map)
	configured := ""
	if tiers != nil {
		configured = strings.ToLower(strings.TrimSpace(pyval.Str(tiers.M[p.Web])))
	}
	if configured == "free" || configured == "paid" {
		return configured == p.Tier
	}
	key := map[string]string{"exa": "EXA_API_KEY", "parallel": "PARALLEL_API_KEY"}[p.Web]
	paid := key != "" && t.env[key] != ""
	if p.Tier == "paid" {
		return paid
	}
	return !paid
}

func (t dashboardTools) webSiblingConfigured(backend string) bool {
	for _, p := range t.providers("web") {
		if p.Web == backend && len(p.Env) > 0 && t.envReady(p) {
			return true
		}
	}
	return false
}

func (t dashboardTools) resolveModelPlugin(name, provider string) (toolsets.Provider, string) {
	row := t.findProvider(name, provider)
	if provider == "" {
		for _, p := range t.providers(name) {
			if t.providerActive(name, p) {
				row = p
				break
			}
		}
	}
	plugin := row.Image
	if name == "video_gen" {
		plugin = row.Video
	}
	if plugin == "" {
		plugin = row.FAL
	}
	return row, plugin
}

func (t dashboardTools) noModels(name string) map[string]any {
	return map[string]any{"name": name, "has_models": false, "models": []map[string]any{}, "current": nil, "default": nil}
}

func (t dashboardTools) modelPanel(name, provider string) map[string]any {
	if name != "image_gen" && name != "video_gen" {
		return t.noModels(name)
	}
	row, plugin := t.resolveModelPlugin(name, provider)
	catalog, ok := toolsets.ModelData.Models[name][plugin]
	if !ok {
		return t.noModels(name)
	}
	current := t.str(name, "model")
	found := false
	for _, model := range catalog.Models {
		if model["id"] == current {
			found = true
			break
		}
	}
	if !found {
		current = ""
		for _, model := range catalog.Models {
			if model["id"] == catalog.Default {
				current, _ = catalog.Default.(string)
				break
			}
		}
	}
	models := make([]map[string]any, 0, len(catalog.Models))
	for _, source := range catalog.Models {
		model := map[string]any{}
		for _, key := range []string{"id", "display", "speed", "strengths", "price"} {
			model[key] = source[key]
		}
		models = append(models, model)
	}
	var currentValue any
	if current != "" {
		currentValue = current
	}
	return map[string]any{"name": name, "has_models": len(models) > 0, "provider": row.Name, "plugin": plugin, "models": models, "current": currentValue, "default": catalog.Default}
}

func (t dashboardTools) saveModel(w http.ResponseWriter, body *pyval.Map, name string) {
	if name != "image_gen" && name != "video_gen" {
		toolBadRequest(w, "Toolset has no model catalog: "+name)
		return
	}
	modelID := strings.TrimSpace(endpointString(body, "model"))
	if modelID == "" {
		toolBadRequest(w, "model is required")
		return
	}
	provider := endpointString(body, "provider")
	row, plugin := t.resolveModelPlugin(name, provider)
	if plugin == "" {
		toolBadRequest(w, "No model-capable backend is active for "+name)
		return
	}
	catalog, ok := toolsets.ModelData.Models[name][plugin]
	if !ok || !slices.ContainsFunc(catalog.Models, func(model map[string]any) bool { return model["id"] == modelID }) {
		toolBadRequest(w, fmt.Sprintf("Unknown model %s for backend %s", pythonStrRepr(modelID), pythonStrRepr(plugin)))
		return
	}
	t.set(name, "model", modelID)
	if !t.persist(w) {
		return
	}
	_ = row
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": name, "model": modelID, "plugin": plugin})
}

func (t dashboardTools) saveProvider(w http.ResponseWriter, body *pyval.Map, name string) {
	provider := endpointString(body, "provider")
	capability := ""
	if raw, ok := body.Get("capability"); ok && raw != nil {
		value, ok := raw.(string)
		if !ok {
			invalidDashboardField(w, "capability", "string_type", "Input should be a valid string")
			return
		}
		capability = value
	}
	if capability != "" || body.M["capability"] != nil {
		if name != "web" {
			toolBadRequest(w, "capability selection is only supported for the web toolset")
			return
		}
		if capability != "search" && capability != "extract" {
			toolBadRequest(w, fmt.Sprintf("Unknown capability: %s (expected 'search' or 'extract')", pythonStrRepr(capability)))
			return
		}
	}
	row := t.findProvider(name, provider)
	if row.Name == "" {
		toolBadRequest(w, fmt.Sprintf("Unknown provider %s for toolset %s", pythonStrRepr(provider), pythonStrRepr(name)))
		return
	}
	if capability != "" {
		if row.Web == "" {
			toolBadRequest(w, fmt.Sprintf("Provider %s has no web backend key", pythonStrRepr(provider)))
			return
		}
		if !slices.Contains(toolsets.ModelData.Web[row.Web], capability) {
			toolBadRequest(w, provider+" does not support "+capability)
			return
		}
		backend := row.Web
		if row.Managed != "" {
			backend = "nous"
		}
		t.set("web", capability+"_backend", backend)
	} else {
		row.Apply(t.cfg)
		switch name {
		case "image_gen", "video_gen":
			if row.Managed != "" {
				t.set(name, "provider", "nous")
				break
			}
			plugin := row.Image
			if name == "video_gen" {
				plugin = row.Video
			}
			if plugin != "" {
				t.set(name, "provider", plugin)
			} else if row.FAL != "" {
				t.set(name, "provider", row.FAL)
			}
		}
	}
	if !t.persist(w) {
		return
	}
	out := map[string]any{"ok": true, "name": name, "provider": provider}
	if capability != "" {
		out["capability"] = capability
	}
	if row.Managed != "" {
		out["needs_nous_auth"] = true
		out["feature"] = row.Managed
	}
	writeJSON(w, http.StatusOK, out)
}

func (t dashboardTools) terminalBackends(ctx context.Context) map[string]any {
	terminal, _ := t.cfg.M["terminal"].(*pyval.Map)
	active := strings.ToLower(t.str("terminal", "backend"))
	if active == "" {
		active = "local"
	}
	rows := make([]map[string]any, 0, len(toolsets.ModelData.Terminal))
	known := false
	for _, row := range toolsets.ModelData.Terminal {
		status, detail := t.probeTerminalBackend(ctx, row["name"], terminal)
		if row["name"] == active {
			known = true
		}
		rows = append(rows, map[string]any{
			"name": row["name"], "label": row["label"], "description": row["description"],
			"active": row["name"] == active, "status": status, "detail": detail,
		})
	}
	if !known {
		active = "local"
		for i := range rows {
			rows[i]["active"] = rows[i]["name"] == "local"
		}
	}
	return map[string]any{"active": active, "backends": rows}
}

func (t dashboardTools) terminalValue(terminal *pyval.Map, key, env string) string {
	if terminal != nil {
		if value, ok := terminal.M[key]; ok && value != nil {
			if text := strings.TrimSpace(pyval.Str(value)); text != "" {
				return text
			}
		}
	}
	return strings.TrimSpace(t.env[env])
}

func (t dashboardTools) probeTerminalBackend(ctx context.Context, name string, terminal *pyval.Map) (string, string) {
	switch name {
	case "local":
		return "ready", ""
	case "docker":
		path, err := t.lookPath("docker")
		if err != nil {
			path, err = t.lookPath("podman")
		}
		if err != nil {
			if override := strings.TrimSpace(t.env["HERMES_DOCKER_BINARY"]); override != "" {
				if executablePath(override) {
					path = override
				}
			}
		}
		if path == "" && runtime.GOOS == "darwin" {
			for _, candidate := range []string{"/usr/local/bin/docker", "/opt/homebrew/bin/docker", "/Applications/Docker.app/Contents/Resources/bin/docker"} {
				if executablePath(candidate) {
					path = candidate
					break
				}
			}
		}
		if path == "" {
			return "needs_setup", "Docker CLI not found — install Docker Desktop, docker-ce, or Podman."
		}
		runtimeName := "Docker"
		if strings.Contains(strings.ToLower(filepath.Base(path)), "podman") {
			runtimeName = "Podman"
		}
		output, code := t.run(ctx, 2*time.Second, path, []string{"version"})
		if code == 0 {
			return "ready", ""
		}
		if code == 124 {
			return "needs_setup", runtimeName + " not responding (timed out)."
		}
		hint := "start Docker and retry"
		if runtimeName == "Podman" {
			hint = "run `podman machine start` and retry"
		}
		_ = output
		return "needs_setup", runtimeName + " not reachable — " + hint + "."
	case "ssh":
		host := t.terminalValue(terminal, "ssh_host", "TERMINAL_SSH_HOST")
		user := t.terminalValue(terminal, "ssh_user", "TERMINAL_SSH_USER")
		missing := []string{}
		if host == "" {
			missing = append(missing, "terminal.ssh_host")
		}
		if user == "" {
			missing = append(missing, "terminal.ssh_user")
		}
		if len(missing) > 0 {
			return "needs_setup", "Set " + strings.Join(missing, " and ") + " in config.yaml (or the matching TERMINAL_SSH_* env vars)."
		}
		return "ready", user + "@" + host
	case "modal":
		if t.env["MODAL_TOKEN_ID"] != "" && t.env["MODAL_TOKEN_SECRET"] != "" {
			return "ready", ""
		}
		return "needs_setup", "Modal credentials not found — set MODAL_TOKEN_ID and MODAL_TOKEN_SECRET (or run `modal setup`)."
	case "daytona":
		if t.env["DAYTONA_API_KEY"] != "" {
			return "ready", ""
		}
		return "needs_setup", "Set DAYTONA_API_KEY to use the Daytona backend."
	}
	return "unavailable", "Unknown backend: " + name
}

func executablePath(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Mode().Perm()&0111 != 0
}

func (t dashboardTools) lookPath(name string) (string, error) {
	if t.probes.LookPath != nil {
		return t.probes.LookPath(name)
	}
	return exec.LookPath(name)
}

func (t dashboardTools) run(ctx context.Context, timeout time.Duration, path string, args []string) (string, int) {
	if t.probes.Run != nil {
		output, code := t.probes.Run(timeout, path, nil, args...)
		return output, code
	}
	result := proc.Run(ctx, proc.Cmd{Argv: append([]string{path}, args...), Timeout: timeout, MaxOutput: 64 << 10})
	if result.Err != nil {
		return "", 2
	}
	if result.TimedOut {
		return string(result.Stdout), 124
	}
	return string(result.Stdout) + string(result.Stderr), result.ExitCode
}

func (t dashboardTools) saveBackend(w http.ResponseWriter, body *pyval.Map) {
	backend := strings.ToLower(strings.TrimSpace(endpointString(body, "backend")))
	names := make([]string, 0, len(toolsets.ModelData.Terminal))
	valid := false
	for _, row := range toolsets.ModelData.Terminal {
		names = append(names, row["name"])
		valid = valid || row["name"] == backend
	}
	if !valid {
		sort.Strings(names)
		toolBadRequest(w, fmt.Sprintf("Unknown terminal backend: %s. Use one of: %s", pythonStrRepr(endpointString(body, "backend")), strings.Join(names, ", ")))
		return
	}
	t.set("terminal", "backend", backend)
	if !t.persist(w) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "backend": backend})
}

func (t dashboardTools) computerStatus() map[string]any {
	if t.probes.ComputerUse != nil {
		return t.probes.ComputerUse(t.Home, t.str("computer_use", "backend"))
	}
	return dashboardComputerUseStatus(t.Home, t.cfg)
}

func dashboardComputerUseStatus(profileHome string, cfg *pyval.Map) map[string]any {
	platform := runtime.GOOS
	supported := platform == "darwin" || platform == "windows" || platform == "linux"
	out := map[string]any{
		"platform": platform, "platform_supported": supported, "installed": false,
		"version": nil, "ready": nil, "can_grant": platform == "darwin", "checks": []map[string]string{},
		"source": nil, "error": nil, "accessibility": nil, "screen_recording": nil, "screen_recording_capturable": nil,
	}
	backend := ""
	if cfg != nil {
		value, _ := config.GetNested(cfg, []string{"computer_use", "backend"})
		backend, _ = value.(string)
		backend = strings.TrimSpace(backend)
	}
	if backend != "" && backend != "cua" {
		out["can_grant"] = false
		out["ready"] = false
		out["error"] = "Computer Use backend " + pythonStrRepr(backend) + " is not supported by hermes-agent-go; use the cua backend."
		return out
	}
	binary := computeruse.ResolveDriver(profileHome)
	if binary == "" {
		return out
	}
	out["installed"] = true
	run := computeruse.RunDriverWithEnv
	env := computeruse.DriverChildEnv(profileHome, computeruse.LoadSettings(profileHome))
	if version, code := run(5*time.Second, binary, env, "--version"); code == 0 {
		if version = strings.TrimSpace(version); version != "" {
			out["version"] = version
		}
	}
	var doctor struct {
		OK     bool `json:"ok"`
		Probes []struct {
			Label   string `json:"label"`
			Status  string `json:"status"`
			Message string `json:"message"`
		} `json:"probes"`
	}
	doctorParsed := false
	if output, code := run(12*time.Second, binary, env, "doctor", "--json"); code == 0 && json.Unmarshal([]byte(output), &doctor) == nil {
		doctorParsed = true
		checks := []map[string]string{}
		for _, probe := range doctor.Probes {
			checks = append(checks, map[string]string{"label": probe.Label, "status": probe.Status, "message": probe.Message})
		}
		out["checks"] = checks
	}
	if platform == "darwin" {
		var permissions struct {
			Accessibility             *bool `json:"accessibility"`
			ScreenRecording           *bool `json:"screen_recording"`
			ScreenRecordingCapturable *bool `json:"screen_recording_capturable"`
			Source                    any   `json:"source"`
		}
		output, code := run(10*time.Second, binary, env, "permissions", "status", "--json")
		if code == 124 {
			out["error"] = "cua-driver permissions status timed out"
		} else if code != 0 || json.Unmarshal([]byte(output), &permissions) != nil {
			out["error"] = "cua-driver permissions status failed"
		} else {
			out["accessibility"] = permissions.Accessibility
			out["screen_recording"] = permissions.ScreenRecording
			out["screen_recording_capturable"] = permissions.ScreenRecordingCapturable
			out["source"] = permissions.Source
			if permissions.Accessibility != nil && permissions.ScreenRecording != nil {
				out["ready"] = *permissions.Accessibility && *permissions.ScreenRecording
			}
		}
	} else {
		if doctorParsed {
			out["ready"] = doctor.OK
		}
	}
	return out
}

func dashboardToolInstalled(profileHome, key string, cfg *pyval.Map) bool {
	switch key {
	case "cua_driver":
		return computeruse.ResolveDriver(profileHome) != ""
	case "xai_grok":
		return dashboardToolEnv(profileHome)["XAI_API_KEY"] != "" || dashboardToolAuth(profileHome, "xai-oauth")
	case "openai_codex":
		return dashboardToolAuth(profileHome, "openai-codex")
	case "browserbase":
		if _, err := exec.LookPath("browser-harness"); err == nil {
			return true
		}
		for _, venv := range []string{dashboardToolEnv(profileHome)["VIRTUAL_ENV"], filepath.Join(profileHome, "hermes-agent", ".venv"), filepath.Join(profileHome, "tools", "packages", "venv")} {
			if venv != "" {
				if files, _ := filepath.Glob(filepath.Join(venv, "lib", "python*", "site-packages", "browser_harness", "run.py")); len(files) > 0 {
					return true
				}
			}
		}
		return false
	case "chromium":
		if _, err := exec.LookPath("browser-harness"); err != nil {
			found := false
			for _, venv := range []string{dashboardToolEnv(profileHome)["VIRTUAL_ENV"], filepath.Join(profileHome, "hermes-agent", ".venv"), filepath.Join(profileHome, "tools", "packages", "venv")} {
				if venv != "" {
					if files, _ := filepath.Glob(filepath.Join(venv, "lib", "python*", "site-packages", "browser_harness", "run.py")); len(files) > 0 {
						found = true
						break
					}
				}
			}
			if !found {
				return false
			}
		}
		path := ""
		if cfg != nil {
			value, _ := config.GetNested(cfg, []string{"browser", "executable_path"})
			path, _ = value.(string)
			path = strings.TrimSpace(path)
		}
		if strings.HasPrefix(path, "~/") {
			if userHome, err := os.UserHomeDir(); err == nil {
				path = filepath.Join(userHome, strings.TrimPrefix(path, "~/"))
			}
		}
		if path != "" {
			return executablePath(path)
		}
		if data, err := os.ReadFile("/etc/hermes/chromium-executable-path"); err == nil && executablePath(strings.TrimSpace(string(data))) {
			return true
		}
		for _, candidate := range []string{filepath.Join(profileHome, "tools", "packages", "chromium-1254"), filepath.Join(profileHome, "tools", "chromium-1254")} {
			if info, err := os.Stat(candidate); err == nil && info.IsDir() {
				return true
			}
		}
		return false
	case "lightpanda":
		for _, path := range []string{"lightpanda", filepath.Join(profileHome, ".lightpanda", "lightpanda"), filepath.Join(profileHome, ".local", "bin", "lightpanda"), filepath.Join(profileHome, "bin", "lightpanda")} {
			if _, err := exec.LookPath(path); err == nil {
				return true
			}
		}
		return false
	default:
		hook, ok := toolsets.Catalog.Hooks[key]
		if !ok || hook.Module == "" {
			return false
		}
		// Check managed provider environments and the active interpreter without
		// importing user packages into this process.
		candidates := []string{filepath.Join(profileHome, "tools", "providers", key, "lib", "python*", "site-packages", hook.Module)}
		for _, venv := range []string{dashboardToolEnv(profileHome)["VIRTUAL_ENV"], filepath.Join(profileHome, "hermes-agent", ".venv"), filepath.Join(profileHome, "tools", "packages", "venv")} {
			if venv != "" {
				candidates = append(candidates, filepath.Join(venv, "lib", "python*", "site-packages", hook.Module))
			}
		}
		for _, candidate := range candidates {
			if files, _ := filepath.Glob(candidate); len(files) > 0 {
				return true
			}
		}
		return false
	}
}

func dashboardToolAuth(profileHome, provider string) bool {
	store := oauth.StoreAt(profileHome, dashboardProfilesRoot())
	if state, err := store.ProviderState(provider); err == nil && state != nil {
		if endpointString(state, "access_token") != "" {
			return true
		}
		if value, _ := config.GetNested(state, []string{"tokens", "access_token"}); pyval.Str(value) != "" {
			return true
		}
	}
	return false
}
