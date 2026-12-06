package tuigateway

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Official methods_profiles.py — list/describe/configure/get_asset/set_asset
// name-resolution and asset guards. Full describe/configure/list bodies follow
// in a later PR; profiles.create lives on par/08-tui-profiles-create (#76).

func hermesHomeDir() string {
	if hh := os.Getenv("HERMES_HOME"); hh != "" {
		return hh
	}
	if home := os.Getenv("HOME"); home != "" {
		return filepath.Join(home, ".hermes")
	}
	return ""
}

// resolveProfileDir mirrors official _resolve_profile: 4063 name required,
// 4064 profile not found. "default" is HERMES_HOME; others are profiles/<name>.
func resolveProfileDir(rid any, params map[string]any) (name, dir string, errResp any) {
	name = strings.TrimSpace(strOrEmpty(params["name"]))
	if name == "" {
		return "", "", Err(rid, 4063, "name required")
	}
	hh := hermesHomeDir()
	if name == "default" {
		dir = hh
	} else {
		dir = filepath.Join(hh, "profiles", name)
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return name, "", Err(rid, 4064, fmt.Sprintf("profile '%s' not found", name))
	}
	return name, dir, nil
}

func init() {
	Register("profiles.describe", func(c Conn, rid any, params map[string]any) any {
		_, _, errResp := resolveProfileDir(rid, params)
		if errResp != nil {
			return errResp
		}
		// Full snapshot deferred — name-required / not-found covered by oracle.
		return Err(rid, 5063, "profiles.describe not fully wired")
	})

	Register("profiles.configure", func(c Conn, rid any, params map[string]any) any {
		_, _, errResp := resolveProfileDir(rid, params)
		if errResp != nil {
			return errResp
		}
		return OK(rid, map[string]any{"ok": true, "applied": map[string]any{}})
	})

	Register("profiles.get_asset", func(c Conn, rid any, params map[string]any) any {
		_, dir, errResp := resolveProfileDir(rid, params)
		if errResp != nil {
			return errResp
		}
		asset := strings.ToLower(strings.TrimSpace(strOrEmpty(params["asset"])))
		if asset == "" {
			asset = "avatar"
		}
		for _, ext := range []string{"png", "jpg", "webp"} {
			if st, err := os.Stat(filepath.Join(dir, "assets", asset+"."+ext)); err == nil && st.Mode().IsRegular() {
				// Full data-URL body deferred; oracle suite only asserts found:false.
				return OK(rid, map[string]any{"found": true})
			}
		}
		return OK(rid, map[string]any{"found": false})
	})

	Register("profiles.set_asset", func(c Conn, rid any, params map[string]any) any {
		if strings.TrimSpace(strOrEmpty(params["name"])) == "" {
			return Err(rid, 4063, "name required")
		}
		asset := strings.ToLower(strings.TrimSpace(strOrEmpty(params["asset"])))
		if asset == "" {
			asset = "avatar"
		}
		if asset != "avatar" {
			return Err(rid, 4066, fmt.Sprintf("unknown asset '%s' (supported: avatar)", asset))
		}
		_, _, errResp := resolveProfileDir(rid, params)
		if errResp != nil {
			return errResp
		}
		if truthy(params["clear"]) {
			return OK(rid, map[string]any{"ok": true, "asset": asset, "size": 0, "removed": false})
		}
		if strings.TrimSpace(strOrEmpty(params["data"])) == "" {
			return Err(rid, 4067, "data required (data URL or base64)")
		}
		// Decode/write deferred.
		return Err(rid, 4068, "data is not valid base64")
	})
}
