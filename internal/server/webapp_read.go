package server

import (
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// WebappReadAPI adds renderer startup reads to the private gateway's
// read-only API. The caller enforces the browser Origin and hands over only
// a session header. No request can choose a different profile or fan out.
func WebappReadAPI(addr, profile string, authorized func(string) bool) http.Handler {
	native := NativeReadAPI(addr, profile, authorized)
	s := &Server{host: "127.0.0.1", role: "gateway", token: mintSessionToken()}
	routes := s.Handler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Host != addr || s.wsClientReason(r) != "" || len(r.Header.Values("Origin")) != 0 || r.Header.Get("Upgrade") != "" {
			http.Error(w, "forbidden", 403)
			return
		}
		if r.Method != http.MethodGet || r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
			http.Error(w, "method not allowed", 405)
			return
		}
		values := r.Header.Values(SessionHeaderName)
		if len(values) != 1 || values[0] == "" || !authorized(values[0]) {
			writeJSON(w, 401, map[string]string{"detail": "Unauthorized"})
			return
		}
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			http.Error(w, "invalid query", 400)
			return
		}
		own := servingScope()
		canonical, err := filepath.EvalSymlinks(own.Home)
		if err != nil || canonical != profile || own.Name == "" {
			http.Error(w, "profile_scope_mismatch", 403)
			return
		}
		for _, key := range []string{"profile", "recents_profile"} {
			for _, v := range q[key] {
				if v != "" && v != own.Name && v != "current" {
					http.Error(w, "profile_scope_mismatch", 403)
					return
				}
			}
		}
		req := r.Clone(r.Context())
		req.Header = make(http.Header)
		req.Header.Set(SessionHeaderName, s.token)
		switch r.URL.Path {
		case "/api/profiles":
			writeJSON(w, 200, map[string]any{"profiles": []any{webappProfile(own)}})
			return
		case "/api/profiles/sessions/sidebar":
			// dashboardTargets("") enumerates every installed profile. Pin the
			// exact owner, even when the named profile itself is called "all".
			q.Set("recents_profile", "current")
		case "/api/profiles/sessions", "/api/profiles/projects/tree":
			q.Set("profile", "current")
		case "/api/ui-preferences":
			q.Del("profile")
		default:
			req.Header.Del(SessionHeaderName)
			req.Header.Set("X-Hermes-Gateway-Ticket", values[0])
			native.ServeHTTP(w, req)
			return
		}
		req.URL.RawQuery = q.Encode()
		routes.ServeHTTP(w, req)
	})
}

// Match web_routers/profiles.py _profile_to_dict for the single active
// profile. Never walk skills, return credentials or load other profiles.
func webappProfile(scope dashboardScope) map[string]any {
	read := func(name string) map[string]any {
		f, err := os.OpenInRoot(scope.Home, name)
		if err != nil {
			return nil
		}
		defer f.Close()
		stat, err := f.Stat()
		if err != nil || !stat.Mode().IsRegular() || stat.Size() > 4<<20 {
			return nil
		}
		var m map[string]any
		if yaml.NewDecoder(io.LimitReader(f, 4<<20)).Decode(&m) != nil {
			return nil
		}
		return m
	}
	meta := read("profile.yaml")
	dist := read("distribution.yaml")
	cfg := read("config.yaml")
	text := func(v any) string { s, _ := v.(string); return strings.TrimSpace(s) }
	nullable := func(v any) any {
		s := text(v)
		if s == "" {
			return nil
		}
		return s
	}
	model, provider := nullable(cfg["model"]), any(nil)
	if block, ok := cfg["model"].(map[string]any); ok {
		model = nullable(block["default"])
		if model == nil {
			model = nullable(block["model"])
		}
		provider = nullable(block["provider"])
	}
	_, envErr := os.Lstat(filepath.Join(scope.Home, ".env"))
	ui, _ := meta["ui_meta"].(map[string]any)
	if ui == nil {
		ui = map[string]any{}
	}
	return map[string]any{
		"name": scope.Name, "path": scope.Home, "is_default": scope.Name == "default",
		"model": model, "provider": provider, "has_env": envErr == nil,
		"skill_count": 0, "gateway_running": true,
		"description": text(meta["description"]), "description_auto": meta["description_auto"] == true,
		"display_name": text(meta["display_name"]), "bot_title": text(meta["bot_title"]), "ui_meta": ui,
		"distribution_name": nullable(dist["name"]), "distribution_version": nullable(dist["version"]),
		"distribution_source": nullable(dist["source"]), "has_alias": false,
	}
}
