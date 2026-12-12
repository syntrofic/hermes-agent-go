package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/gateway"
)

// Only an explicit bundle path or the installed sibling directory is trusted.
// Do not pick up a web/index.html from a repository the user is visiting.
func dashboardDirectory(dir string) (string, error) {
	if dir == "" {
		dir = os.Getenv("HERMES_WEB_DIST")
	}
	if dir != "" {
		return filepath.Abs(dir)
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(exe), "web"), nil
}

func (s *Server) prepareDashboard(dir, initialProfile string) error {
	if s.authRequired || !IsLoopbackHost(s.host) {
		return fmt.Errorf("dashboard requires a loopback bind")
	}
	dir, err := dashboardDirectory(dir)
	if err != nil {
		return err
	}
	f, err := os.OpenInRoot(dir, "index.html")
	if err != nil {
		return fmt.Errorf("dashboard bundle unavailable in %s (run scripts/build_frontends.sh or set HERMES_WEB_DIST)", dir)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > 4<<20 {
		return fmt.Errorf("invalid dashboard index.html")
	}
	index, err := io.ReadAll(io.LimitReader(f, 4<<20))
	if err != nil {
		return err
	}
	if !bytes.Contains(index, []byte("<head>")) {
		return fmt.Errorf("invalid dashboard index.html")
	}
	js := func(value string) string { b, _ := json.Marshal(value); return string(b) }
	profile := gateway.ActiveProfileName()
	if profile == "" {
		profile = "default"
	}
	script := "<head><script>window.__HERMES_SESSION_TOKEN__=" + js(s.token) + ";" +
		"window.__HERMES_DASHBOARD_EMBEDDED_CHAT__=true;" +
		"window.__HERMES_BASE_PATH__=\"\";window.__HERMES_AUTH_REQUIRED__=false;" +
		"window.__HERMES_INITIAL_PROFILE__=" + js(initialProfile) + ";" +
		"window.__HERMES_DASHBOARD_PROFILE__=" + js(profile) + ";</script>"
	s.webDir = dir
	s.index = bytes.Replace(index, []byte("<head>"), []byte(script), 1)
	return nil
}

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", 405)
		return
	}
	if !s.servesSpa || s.authRequired || !IsLoopbackHost(s.host) || s.wsClientReason(r) != "" || s.wsHostOriginReason(r) != "" {
		http.Error(w, "forbidden", 403)
		return
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || u.Scheme != "http" || !strings.EqualFold(u.Host, r.Host) {
			http.Error(w, "forbidden", 403)
			return
		}
	}
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" && r.Header.Get("Sec-Fetch-Mode") != "navigate" {
		http.Error(w, "forbidden", 403)
		return
	}
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "api" || strings.HasPrefix(name, "api/") || strings.Contains(name, "\\") || strings.HasPrefix(name, ".") {
		http.NotFound(w, r)
		return
	}
	static := name == "favicon.ico"
	for _, prefix := range []string{"assets/", "fonts/", "fonts-terminal/", "ds-assets/"} {
		static = static || strings.HasPrefix(name, prefix)
	}
	if static {
		if !fs.ValidPath(name) {
			http.NotFound(w, r)
			return
		}
		f, err := os.OpenInRoot(s.webDir, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || !st.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		if strings.HasPrefix(name, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		http.ServeContent(w, r, name, st.ModTime(), f)
		return
	}
	if name != "index.html" && path.Ext(name) != "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(s.index))
}
