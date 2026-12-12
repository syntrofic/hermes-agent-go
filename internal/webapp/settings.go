// Package webapp implements the private, browser-hosted Desktop surface.
// The native control socket remains the sole issuer of browser launch links.
package webapp

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

const (
	Revision = "a6d60eda2aa6d0bf59189a79647ca8e35600a141"
	NotBuilt = "The Webapp is not built"
)

type Settings struct {
	Enabled bool
	Host    string
	Port    int
	Reason  string
}

func ReadSettings(home string) Settings {
	s := Settings{Host: "127.0.0.1", Port: 9120}
	path := filepath.Join(home, "config.yaml")
	cfg, err := config.Load(path)
	if err != nil {
		s.Reason = fmt.Sprintf("%s could not be read (%s)", path, err)
		return s
	}
	raw := cfg.M["webapp"]
	if raw == nil {
		return s
	}
	block, ok := raw.(*pyval.Map)
	if !ok {
		s.Reason = "webapp in " + path + " must be a mapping"
		return s
	}
	enabled, ok := block.Get("enabled")
	if !ok || enabled == false {
		return s
	}
	if enabled != true {
		s.Reason = "webapp.enabled must be true or false in " + path
		return s
	}
	if v, ok := block.Get("host"); ok {
		host, _ := v.(string)
		host = strings.ToLower(strings.TrimSpace(host))
		if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") && strings.Contains(host, ":") {
			host = host[1 : len(host)-1]
		}
		if ip := net.ParseIP(host); ip != nil {
			if ip.To4() != nil && strings.Contains(host, ":") {
				host = ""
			} else {
				host = ip.String()
			}
		} else if host != "localhost" {
			s.Reason = "webapp.host must be 127.0.0.1, ::1, localhost, 0.0.0.0, :: or one IP address of this machine in " + path
			return s
		}
		s.Host = host
	}
	if v, ok := block.Get("port"); ok {
		port := 0
		switch x := v.(type) {
		case int64:
			if x >= 1 && x <= 65535 {
				port = int(x)
			}
		case string:
			if strings.Trim(x, "0123456789") == "" {
				port, _ = strconv.Atoi(x)
			}
		}
		if port < 1 || port > 65535 {
			s.Reason = "webapp.port must be a port number (1-65535) in " + path
			return s
		}
		s.Port = port
	}
	public := false
	if v := block.M["public_url"]; v != nil && v != "" {
		text, ok := v.(string)
		u, err := url.Parse(strings.TrimSpace(text))
		if !ok || err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || strings.ContainsAny(text, "?#") {
			s.Reason = "webapp.public_url must be an http:// or https:// address with no credentials, query or fragment in " + path
			return s
		}
		public = true
	}
	// Never weaken public or proxy authentication by falling back to the
	// operator's loopback token on a sign-in protected deployment.
	if public || (s.Host != "localhost" && s.Host != "127.0.0.1" && s.Host != "::1") {
		s.Reason = "webapp.host or webapp.public_url requires a sign-in gate that this local gateway does not provide"
		return s
	}
	s.Enabled = true
	return s
}

// Dist never searches the caller's working directory for scripts or assets.
func Dist() string {
	if value := os.Getenv("HERMES_WEBAPP_DIST"); value != "" {
		if value == "~" || strings.HasPrefix(value, "~/") {
			if h, err := os.UserHomeDir(); err == nil {
				value = filepath.Join(h, strings.TrimPrefix(value, "~"))
			}
		}
		return filepath.Clean(value)
	}
	executable, err := os.Executable()
	if err != nil || !filepath.IsAbs(executable) {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(executable); err == nil {
		executable = resolved
	}
	dir := filepath.Dir(executable)
	if _, err := os.Stat(filepath.Join(dir, "scripts", "build_webapp.sh")); err == nil && filepath.Base(dir) != "dist" {
		return filepath.Join(dir, "dist", "webapp")
	}
	return filepath.Join(dir, "webapp")
}

func HasIndex(dist string) bool {
	if dist == "" {
		return false
	}
	root, err := os.OpenRoot(dist)
	if err != nil {
		return false
	}
	defer root.Close()
	st, err := root.Stat("index.html")
	return err == nil && st.Mode().IsRegular()
}

func Missing(dist string) string {
	if !HasIndex(dist) {
		return fmt.Sprintf("%s (%s is missing). Run hermes webapp to build it.", NotBuilt, filepath.Join(dist, "index.html"))
	}
	if _, err := os.Lstat(filepath.Join(dist, ".hermes-stale")); !os.IsNotExist(err) {
		return NotBuilt + " for this version of Hermes: hermes update could not rebuild it. Run hermes webapp to rebuild it."
	}
	return ""
}
