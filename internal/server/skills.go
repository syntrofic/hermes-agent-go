package server

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/curator"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

func (s *Server) registerSkills(mux *http.ServeMux) {
	for pattern, op := range map[string]string{
		"GET /api/skills": "list", "POST /api/skills": "create", "PUT /api/skills/content": "edit", "GET /api/skills/content": "content",
		"PUT /api/skills/lock": "locked", "PUT /api/skills/toggle": "enabled",
		"GET /api/skills/hub/sources": "sources", "GET /api/skills/hub/search": "search", "GET /api/skills/hub/official": "official",
		"GET /api/skills/hub/preview": "preview", "GET /api/skills/hub/scan": "scan", "GET /api/skills/hub/updates": "updates",
		"POST /api/skills/hub/install": "install", "POST /api/skills/hub/uninstall": "uninstall", "POST /api/skills/hub/update": "update",
	} {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if !s.allowLocalAdmin(w, r, "Skill", false) {
				return
			}
			body := pyval.NewMap()
			if r.Method != http.MethodGet && r.Method != http.MethodHead && !(op == "update" && r.ContentLength == 0) {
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
			if !safeSkillProfile(scope.Home) {
				configWriteFailure(w)
				return
			}
			switch op {
			case "list":
				writeJSON(w, 200, scope.dashboardSkills())
			case "create", "edit", "content", "locked", "enabled":
				scope.skillEditor(w, r, body, op)
			case "install", "uninstall", "update":
				s.spawnSkillAction(w, r, scope, body, op)
			default:
				scope.skillsHub(w, r, op)
			}
		})
	}
}

// Profile-local files must never be redirected into another profile. Explicit
// external skill roots are resolved separately by the shared skill manager.
func safeSkillProfile(dir string) bool {
	for _, rel := range []string{"skills", "skills/.hub", "skills/.hub/quarantine"} {
		info, err := os.Lstat(filepath.Join(dir, rel))
		if !os.IsNotExist(err) && (err != nil || !info.IsDir()) {
			return false
		}
	}
	for _, rel := range []string{"config.yaml", ".env", "skills/.bundled_manifest", "skills/.hub/lock.json"} {
		if !dashboardFileAllowed(filepath.Join(dir, rel)) {
			return false
		}
	}
	return true
}
func (scope dashboardScope) dashboardSkillOpts() skills.ScanOpts {
	opts := skills.DefaultScanOpts()
	opts.HermesHome = scope.Home
	opts.PlatformDisabled = map[string][]string{}
	return skills.LoadOptsFromConfig(opts)
}
func (scope dashboardScope) dashboardSkills() []map[string]any {
	opts := scope.dashboardSkillOpts()
	disabled := map[string]bool{}
	for _, name := range skills.DisabledNames(opts) {
		disabled[name] = true
	}
	usage, _ := curator.UsageAt(scope.Home)
	hub := skills.HubForProfile(scope.Home)
	provenance := map[string]string{}
	key := map[string]string{}
	for _, entry := range skills.Scan(opts) {
		if !entry.Visible || entry.LoadName == "" {
			continue
		}
		key[entry.LoadName] = filepath.Base(filepath.Dir(entry.Path))
		if entry.Tier == skills.TierExternal || entry.Tier == skills.TierCreateDir {
			provenance[entry.LoadName] = "external"
		}
	}
	for name := range hub.BundledManifest() {
		provenance[filepath.Base(name)] = "bundled"
	}
	for _, entry := range hub.Lock().ListInstalled() {
		provenance[entry.Name] = "hub"
	}
	out := []map[string]any{}
	for _, row := range skills.AllListEntries(opts) {
		dir := key[row.Name]
		if dir == "" {
			dir = row.Name
		}
		source := provenance[row.Name]
		if source == "" {
			source = "agent"
		}
		out = append(out, map[string]any{"name": row.Name, "category": row.Category, "description": row.Description, "enabled": !disabled[row.Name], "usage": usage.Activity(row.Name), "locked": usage.Locked(dir), "provenance": source})
	}
	return out
}
func (scope dashboardScope) skillEditor(w http.ResponseWriter, r *http.Request, body *pyval.Map, op string) {
	name := r.URL.Query().Get("name")
	if op == "content" {
		if !r.URL.Query().Has("name") {
			writeJSON(w, 422, map[string]any{"detail": []any{map[string]any{"loc": []string{"query", "name"}, "type": "missing", "msg": "Field required", "input": nil}}})
			return
		}
	} else {
		var ok bool
		name, ok = dashboardString(w, body, "name")
		if !ok {
			return
		}
	}
	opts := scope.dashboardSkillOpts()
	env := tools.Env{HermesHome: scope.Home, Home: opts.Home, Cwd: opts.Cwd}
	fail := func(status int, message string) { writeJSON(w, status, map[string]string{"detail": message}) }
	missing := func() { fail(404, fmt.Sprintf("Skill '%s' not found.", name)) }
	switch op {
	case "content":
		path, ok := tools.SkillEditorPath(name, env)
		if !ok {
			missing()
			return
		}
		if !dashboardFileAllowed(path) {
			missing()
			return
		}
		file, err := os.Open(path)
		if os.IsNotExist(err) {
			fail(404, fmt.Sprintf("Skill '%s' has no SKILL.md.", name))
			return
		}
		if err != nil {
			configWriteFailure(w)
			return
		}
		defer file.Close()
		raw, err := io.ReadAll(io.LimitReader(file, 8<<20+1))
		if err != nil || len(raw) > 8<<20 || !utf8.Valid(raw) {
			configWriteFailure(w)
			return
		}
		content := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(strings.TrimPrefix(string(raw), "\ufeff"))
		writeJSON(w, 200, map[string]any{"name": name, "content": content, "path": path})
	case "create", "edit":
		content, ok := dashboardString(w, body, "content")
		if !ok {
			return
		}
		var category string
		if op == "create" && body.M["category"] != nil {
			category, ok = dashboardString(w, body, "category")
			if !ok {
				return
			}
		}
		result := tools.EditUserSkill(op == "create", name, content, category, env)
		if result["success"] != true {
			reason, _ := result["error"].(string)
			status := 400
			if op == "edit" && strings.Contains(strings.ToLower(reason), "not found") {
				status = 404
			}
			fail(status, reason)
			return
		}
		writeJSON(w, 200, result)
	case "locked", "enabled":
		value, ok := body.M[op].(bool)
		if !ok {
			invalidDashboardField(w, op, "bool_type", "Input should be a valid boolean")
			return
		}
		dashboardConfigLock.Lock()
		defer dashboardConfigLock.Unlock()
		if op == "locked" {
			key, ok := tools.SetUserSkillLock(name, value, env)
			if key == "" {
				missing()
				return
			}
			if !ok {
				verb := "lock"
				if !value {
					verb = "unlock"
				}
				fail(500, fmt.Sprintf("Could not %s '%s': skills/.usage.json is damaged or not writable.", verb, key))
				return
			}
		} else {
			if err := scope.toggleSkill(name, value); err != nil {
				configWriteFailure(w)
				return
			}
		}
		writeJSON(w, 200, map[string]any{"ok": true, "name": name, op: value})
	}
}
func (scope dashboardScope) toggleSkill(name string, enabled bool) error {
	current := skills.DisabledNames(scope.dashboardSkillOpts())
	var keys []string
	for _, k := range current {
		if k != name {
			keys = append(keys, k)
		}
	}
	if !enabled && name != "hermes-agent" {
		keys = append(keys, name)
	}
	sort.Strings(keys)
	disabled := make([]any, len(keys))
	for i, k := range keys {
		disabled[i] = k
	}
	return config.WriteConfigKeys(filepath.Join(scope.Home, "config.yaml"), config.KV{Key: "skills.disabled", Value: disabled})
}
