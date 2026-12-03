// Package home resolves the Hermes home directory (hermes_constants.get_hermes_home).
package home

import (
	"os"
	"os/user"
	"path/filepath"
	"strings"
)

func expand(p string) string {
	p = os.ExpandEnv(p)
	if p == "~" || strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(h, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

// Dir returns $HERMES_HOME, else ~/.hermes (+ HERMES_DATA_DIR_SUFFIX).
func Dir() string {
	if v := strings.TrimSpace(os.Getenv("HERMES_HOME")); v != "" {
		return expand(v)
	}
	h, err := os.UserHomeDir()
	if err != nil || h == "" {
		if u, e := user.Current(); e == nil {
			h = u.HomeDir
		}
	}
	return filepath.Join(h, ".hermes"+os.Getenv("HERMES_DATA_DIR_SUFFIX"))
}

func ConfigPath() string { return filepath.Join(Dir(), "config.yaml") }
func EnvPath() string    { return filepath.Join(Dir(), ".env") }

// Display is display_hermes_home: "~/…" when the home is under the user home, else the raw path.
func Display() string {
	h := Dir()
	userHome, err := os.UserHomeDir()
	if err != nil || userHome == "" {
		return h
	}
	if h == userHome {
		return "~"
	}
	pref := strings.TrimRight(userHome, "/") + "/"
	if strings.HasPrefix(h, pref) {
		return "~/" + strings.TrimPrefix(h, pref)
	}
	return h
}
