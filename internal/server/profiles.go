package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/gateway"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/mcpadmin"
	"github.com/syntrofic/hermes-agent-go/internal/profile"
	"github.com/syntrofic/hermes-agent-go/internal/profiledesc"
	"github.com/syntrofic/hermes-agent-go/internal/toolsets"
)

// ProfileActions keeps the CLI's identity, archive and desktop integrations
// outside the HTTP layer. Embedded read-only listeners never receive them.
type ProfileActions struct {
	Rename   func(name, newName string) (string, error)
	Delete   func(name string) (pending bool, err error)
	Export   func(name, output string, files map[string]string) (string, error)
	Import   func(archive, name string) (string, error)
	Terminal func(name string) error
}

var profileMutation sync.Mutex

func (s *Server) registerProfiles(mux *http.ServeMux) {
	const base = "/api/profiles"
	for _, route := range []string{"GET " + base, "GET " + base + "/active", "POST " + base, "POST " + base + "/active", "POST " + base + "/import", "PATCH " + base + "/{name}", "DELETE " + base + "/{name}"} {
		mux.HandleFunc(route, s.dashboardProfiles)
	}
	for _, route := range []string{"GET setup-command", "GET soul", "GET desktop-overlay", "PUT soul", "PUT description", "POST describe-auto", "POST export", "POST open-terminal"} {
		method, action, _ := strings.Cut(route, " ")
		mux.HandleFunc(method+" "+base+"/{name}/"+action, s.profileAction(action))
	}
}

func dashboardProfileError(w http.ResponseWriter, e error) {
	status := 400
	if errors.Is(e, os.ErrNotExist) || strings.Contains(e.Error(), "does not exist") || strings.HasPrefix(e.Error(), "Archive not found:") {
		status = 404
	}
	dashboardFailure(w, status, profile.RedactCreateText(e.Error()))
}

func readDesktop(dir string) (any, bool, error) {
	path := filepath.Join(dir, "desktop.json")
	st, e := os.Lstat(path)
	if os.IsNotExist(e) {
		return nil, false, nil
	}
	if e != nil || !st.Mode().IsRegular() || st.Size() > 4<<20 {
		return nil, false, errors.New("invalid desktop.json")
	}
	b, e := os.ReadFile(path)
	if e != nil {
		return nil, false, e
	}
	var overlay any
	e = json.Unmarshal([]byte(strings.TrimPrefix(string(b), "\ufeff")), &overlay)
	return overlay, true, e
}
func setDashboardActive(name string) error {
	path := filepath.Join(dashboardProfilesRoot(), "active_profile")
	if !dashboardFileAllowed(path) {
		return errors.New("invalid active profile marker")
	}
	if name == "default" {
		if e := os.Remove(path); e != nil && !os.IsNotExist(e) {
			return e
		}
		return nil
	}
	temp, e := os.CreateTemp(filepath.Dir(path), ".active-*")
	if e != nil {
		return e
	}
	defer os.Remove(temp.Name())
	_, e = temp.WriteString(name + "\n")
	if closeErr := temp.Close(); e == nil {
		e = closeErr
	}
	if e != nil {
		return e
	}
	return os.Rename(temp.Name(), path)
}

func (s *Server) dashboardProfiles(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" {
		if !s.requireToken(w, r) {
			return
		}
		if strings.HasSuffix(r.URL.Path, "/active") {
			active := "default"
			root := dashboardProfilesRoot()
			if dashboardFileAllowed(filepath.Join(root, "active_profile")) {
				if n := home.ReadActiveProfile(root); n != "" {
					active = n
				}
			}
			writeJSON(w, 200, map[string]any{"active": active, "current": gateway.ActiveProfileName()})
			return
		}
		scopes, _, _ := dashboardTargets("all")
		profiles := []map[string]any{}
		for _, scope := range scopes {
			row := webappProfile(scope)
			row["gateway_running"] = gateway.ProbeHome(scope.Home).Running
			row["has_alias"] = profile.HasAlias(scope.Name)
			row["skill_count"] = len(profiledesc.SkillNames(scope.Home))
			if ui, ok := row["ui_meta"].(map[string]any); ok {
				if bots, ok := ui["hermes-bots"].(map[string]any); ok && kbText(bots["title"]) != "" {
					row["bot_title"] = kbText(bots["title"])
				}
			}
			profiles = append(profiles, row)
		}
		writeJSON(w, 200, map[string]any{"profiles": profiles})
		return
	}
	if !s.allowLocalAdmin(w, r, "Profile", false) {
		return
	}
	profileMutation.Lock()
	defer profileMutation.Unlock()
	if st, e := os.Lstat(filepath.Join(dashboardProfilesRoot(), "profiles")); e == nil && !st.IsDir() {
		dashboardFailure(w, 400, "Invalid profiles directory")
		return
	}
	if r.Method == "POST" {
		switch r.URL.Path {
		case "/api/profiles":
			s.createDashboardProfile(w, r)
		case "/api/profiles/active":
			var body struct{ Name *string }
			if !dashboardJSON(w, r, &body) {
				return
			}
			if body.Name == nil {
				dashboardFailure(w, 422, "name required")
				return
			}
			name, e := home.CanonValid(*body.Name)
			if e != nil {
				dashboardProfileError(w, e)
				return
			}
			if _, ok := liveProfileHome(name); !ok {
				dashboardFailure(w, 404, fmt.Sprintf("Profile '%s' does not exist.", name))
				return
			}
			if e = setDashboardActive(name); e != nil {
				dashboardProfileError(w, e)
				return
			}
			writeJSON(w, 200, map[string]any{"ok": true, "active": name})
		case "/api/profiles/import":
			var body struct {
				Archive *string
				Name    string
			}
			if !dashboardJSON(w, r, &body) {
				return
			}
			if body.Archive == nil {
				dashboardFailure(w, 422, "archive required")
				return
			}
			archive := strings.TrimSpace(*body.Archive)
			if archive == "" {
				dashboardFailure(w, 400, "archive path is required")
				return
			}
			if s.profiles.Import == nil {
				dashboardFailure(w, 503, "Profile import unavailable")
				return
			}
			path, e := s.profiles.Import(archive, strings.TrimSpace(body.Name))
			if e != nil {
				dashboardProfileError(w, e)
				return
			}
			desktop, _, _ := readDesktop(path)
			writeJSON(w, 200, map[string]any{"ok": true, "name": filepath.Base(path), "path": path, "desktop": desktop})
		}
		return
	}
	name, e := home.CanonValid(r.PathValue("name"))
	if e != nil {
		dashboardProfileError(w, e)
		return
	}
	scope, code, p := resolveDashboardProfile(name, false)
	if code != 0 {
		writeJSON(w, code, p)
		return
	}
	if name != "default" && (scope.Home == servingScope().Home || gateway.ProbeHome(scope.Home).Running) {
		dashboardFailure(w, 409, "Profile is in use")
		return
	}
	if r.Method == "PATCH" {
		var body struct {
			NewName *string `json:"new_name"`
		}
		if !dashboardJSON(w, r, &body) {
			return
		}
		if body.NewName == nil {
			dashboardFailure(w, 422, "new_name required")
			return
		}
		if s.profiles.Rename == nil {
			dashboardFailure(w, 503, "Profile rename unavailable")
			return
		}
		path, e := s.profiles.Rename(name, *body.NewName)
		if e != nil {
			dashboardProfileError(w, e)
			return
		}
		out := map[string]any{"ok": true, "name": filepath.Base(path), "path": path}
		if name == "default" {
			out["name"] = "default"
			out["display_name"] = strings.TrimSpace(*body.NewName)
		}
		writeJSON(w, 200, out)
		return
	}
	if name == "default" {
		dashboardFailure(w, 400, "Cannot delete the default profile (~/.hermes).\nTo remove everything, use: hermes uninstall")
		return
	}
	if s.profiles.Delete == nil {
		dashboardFailure(w, 503, "Profile deletion unavailable")
		return
	}
	pending, e := s.profiles.Delete(name)
	if e != nil {
		dashboardProfileError(w, e)
		return
	}
	out := map[string]any{"ok": true, "path": scope.Home}
	if pending {
		out["identity_settled"] = false
		out["settlement_pending"] = true
		out["retry_command"] = "hermes profile purge-identity " + name
	}
	writeJSON(w, 200, out)
}

func (s *Server) profileAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if action == "export" || action == "open-terminal" {
			if !s.allowLocalAdmin(w, r, "Profile", false) {
				return
			}
		} else if !s.requireToken(w, r) {
			return
		}
		name := r.PathValue("name")
		scope, code, p := resolveDashboardProfile(name, false)
		if code != 0 {
			writeJSON(w, code, p)
			return
		}
		dir := scope.Home
		switch action {
		case "setup-command", "open-terminal":
			command := scope.Name + " setup"
			if scope.Name == "default" {
				command = "hermes setup"
			}
			out := map[string]any{"command": command}
			if action == "open-terminal" {
				if s.profiles.Terminal == nil {
					dashboardFailure(w, 503, "Terminal launch unavailable")
					return
				}
				if e := s.profiles.Terminal(scope.Name); e != nil {
					dashboardFailure(w, 400, e.Error())
					return
				}
				out["ok"] = true
			}
			writeJSON(w, 200, out)
		case "desktop-overlay":
			overlay, exists, e := readDesktop(dir)
			if e != nil {
				dashboardFailure(w, 500, "Could not read desktop.json")
				return
			}
			writeJSON(w, 200, map[string]any{"exists": exists, "desktop": overlay})
		case "soul":
			if r.Method == "GET" {
				path := filepath.Join(dir, "SOUL.md")
				if !dashboardFileAllowed(path) {
					dashboardFailure(w, 500, "Could not read SOUL.md")
					return
				}
				b, e := os.ReadFile(path)
				if e != nil && !os.IsNotExist(e) {
					dashboardFailure(w, 500, "Could not read SOUL.md")
					return
				}
				writeJSON(w, 200, map[string]any{"exists": e == nil, "content": strings.TrimPrefix(string(b), "\ufeff")})
				return
			}
			var body struct{ Content *string }
			if !dashboardJSON(w, r, &body) {
				return
			}
			if body.Content == nil {
				dashboardFailure(w, 422, "content required")
				return
			}
			if e := profiledesc.SaveSoul(dir, *body.Content); e != nil {
				dashboardFailure(w, 500, "Could not write SOUL.md")
				return
			}
			writeJSON(w, 200, map[string]bool{"ok": true})
		case "description":
			var body struct{ Description string }
			if !dashboardJSON(w, r, &body) {
				return
			}
			text := strings.TrimSpace(body.Description)
			if e := profiledesc.Save(dir, text, false, true); e != nil {
				dashboardFailure(w, 500, "Could not write profile description")
				return
			}
			writeJSON(w, 200, map[string]any{"ok": true, "description": text, "description_auto": false})
		case "describe-auto":
			var body struct{ Overwrite bool }
			if !dashboardJSON(w, r, &body) {
				return
			}
			outcome := profiledesc.Describe(r.Context(), scope.Name, dir, body.Overwrite)
			writeJSON(w, 200, map[string]any{"ok": outcome.OK, "description_auto": outcome.OK, "reason": outcome.Reason, "description": outcome.Description})
		case "export":
			var body struct {
				Output string
				Extras map[string]string `json:"extra_files"`
			}
			if !dashboardJSON(w, r, &body) {
				return
			}
			if s.profiles.Export == nil {
				dashboardFailure(w, 503, "Profile export unavailable")
				return
			}
			path, e := s.profiles.Export(scope.Name, strings.TrimSpace(body.Output), body.Extras)
			if e != nil {
				dashboardProfileError(w, e)
				return
			}
			writeJSON(w, 200, map[string]any{"ok": true, "archive": path})
		}
	}
}

type dashboardProfileCreate struct {
	Name                         *string
	Description, Model, Provider string
	Soul                         *string
	CloneFrom                    string           `json:"clone_from"`
	CloneDefault                 bool             `json:"clone_from_default"`
	CloneAll                     bool             `json:"clone_all"`
	CloneChannels                bool             `json:"clone_channels"`
	NoSkills                     bool             `json:"no_skills"`
	MCP                          []map[string]any `json:"mcp_servers"`
	Keep                         []string         `json:"keep_skills"`
	Mirror                       bool             `json:"mirror_credentials"`
	Share                        bool             `json:"share_auth"`
	Hub                          []string         `json:"hub_skills"`
}

func (s *Server) createDashboardProfile(w http.ResponseWriter, r *http.Request) {
	form := dashboardProfileCreate{Mirror: true, Share: true}
	if !dashboardJSON(w, r, &form) {
		return
	}
	if form.Name == nil {
		dashboardFailure(w, 422, "name required")
		return
	}
	name, e := home.CanonValid(*form.Name)
	if e != nil {
		dashboardProfileError(w, e)
		return
	}
	req := profile.Request{Name: name, Alias: true, Quiet: true, Description: form.Description, CloneAll: form.CloneAll, CloneChannels: form.CloneChannels, NoSkills: form.NoSkills, Model: strings.TrimSpace(form.Model), Provider: strings.TrimSpace(form.Provider), MirrorCredentials: form.Mirror, ShareAuth: form.Share}
	if src := strings.TrimSpace(form.CloneFrom); src != "" || form.CloneAll || form.CloneDefault {
		if src == "" {
			src = "default"
		}
		from, e := home.CanonValid(src)
		if e != nil {
			dashboardProfileError(w, e)
			return
		}
		if _, ok := liveProfileHome(from); !ok {
			dashboardFailure(w, 400, "Clone source unavailable")
			return
		}
		req.CloneFrom = &from
		req.CloneConfig = !form.CloneAll
	}
	if form.Soul != nil {
		req.Soul = *form.Soul
	}
	res, e := profile.Provision(req)
	if e != nil {
		dashboardProfileError(w, e)
		return
	}
	warnings := append([]string{}, res.Warnings...)
	if form.Soul != nil && *form.Soul == "" {
		if e = profiledesc.SaveSoul(res.Path, ""); e != nil {
			warnings = append(warnings, "SOUL.md: "+e.Error())
		}
	}
	if len(form.Keep) > 0 {
		res.SkillsDisabled, e = disableUnselected(res.Path, form.Keep)
		if e != nil {
			warnings = append(warnings, "skill selection: "+e.Error())
		}
	}
	for _, entry := range form.MCP {
		scope := mcpadmin.Scope{Home: res.Path, Dashboard: true}
		if _, failure := scope.Mutate("add", kbText(entry["name"]), mcpadmin.FromMap(entry)); failure != nil {
			warnings = append(warnings, "MCP servers: "+failure.Message)
		} else {
			res.MCPWritten++
		}
	}
	installs := []map[string]any{}
	for _, ident := range form.Hub {
		key := strings.TrimSpace(ident)
		if key == "" {
			continue
		}
		result := map[string]any{"identifier": key, "pid": nil}
		if !strings.HasPrefix(key, "-") && !strings.ContainsAny(key, "\x00\r\n\\") && !strings.Contains("/"+key+"/", "/../") && len(key) <= 4096 && !strings.HasPrefix(key, "/") {
			if pid, err := s.gatewayActions.spawn("action-"+skillActionName("install", key, name), []string{"-p", name, "skills", "install", key, "--yes"}); err == nil {
				result["pid"] = pid
			}
		}
		installs = append(installs, result)
	}
	writeJSON(w, 200, map[string]any{"ok": true, "name": *form.Name, "path": res.Path, "model_set": res.ModelSet, "model_error": res.ModelError, "mcp_written": res.MCPWritten, "skills_disabled": res.SkillsDisabled, "hub_installs": installs, "soul_set": form.Soul != nil, "warnings": warnings})
}

func disableUnselected(dir string, keep []string) (int, error) {
	dashboardConfigLock.Lock()
	defer dashboardConfigLock.Unlock()
	path := filepath.Join(dir, "config.yaml")
	if !dashboardFileAllowed(path) || config.IsKeyManaged("skills.disabled") {
		return 0, errors.New("profile config is read-only")
	}
	cfg, e := config.LoadUser(path)
	if e != nil {
		return 0, e
	}
	wanted := map[string]bool{}
	for _, name := range keep {
		wanted[strings.TrimSpace(name)] = true
	}
	disabled := toolsets.Set{}
	for _, name := range toolsets.ParseConfigStringList(kbGet(cfg, "skills.disabled", nil)) {
		disabled[name] = true
	}
	before := len(disabled)
	for _, s := range profiledesc.SkillNames(dir) {
		name := filepath.Base(s)
		if !wanted[name] {
			disabled[name] = true
		}
	}
	if len(disabled) == before {
		return 0, nil
	}
	names := []any{}
	for _, s := range disabled.Sorted() {
		names = append(names, s)
	}
	if e = config.WriteConfigKeys(path, config.KV{Key: "skills.disabled", Value: names}); e != nil {
		return 0, e
	}
	return len(disabled) - before, nil
}
