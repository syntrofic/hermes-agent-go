package tuigateway

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
)


func profilesListHomeDir() string {
	if hh := os.Getenv("HERMES_HOME"); hh != "" {
		return hh
	}
	if home := os.Getenv("HOME"); home != "" {
		return filepath.Join(home, ".hermes")
	}
	return ""
}

// Official methods_profiles.profiles.list — default-profile roster row + install_id.

func init() {
	Register("profiles.list", func(c Conn, rid any, params map[string]any) any {
		hh := profilesListHomeDir()
		includeSessions := true
		if raw, ok := params["include_sessions"]; ok {
			includeSessions = truthy(raw)
		}
		row := map[string]any{
			"name":           "default",
			"path":           hh,
			"is_default":     true,
			"model":          nil,
			"provider":       nil,
			"description":    "",
			"display_name":   "",
			"skill_count":    0,
			"previous_names": []any{},
			"has_avatar":     false,
			"ui_meta_revisions": map[string]any{},
		}
		if includeSessions {
			row["last_session"] = nil
			row["worker_session"] = nil
			row["canonical_session"] = nil
		}
		// Additional named profiles under HERMES_HOME/profiles/<name>.
		profiles := []any{row}
		entries, _ := os.ReadDir(filepath.Join(hh, "profiles"))
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			pdir := filepath.Join(hh, "profiles", e.Name())
			prow := map[string]any{
				"name":              e.Name(),
				"path":              pdir,
				"is_default":        false,
				"model":             nil,
				"provider":          nil,
				"description":       "",
				"display_name":      "",
				"skill_count":       0,
				"previous_names":    []any{},
				"has_avatar":        false,
				"ui_meta_revisions": map[string]any{},
			}
			if includeSessions {
				prow["last_session"] = nil
				prow["worker_session"] = nil
				prow["canonical_session"] = nil
			}
			profiles = append(profiles, prow)
		}
		return OK(rid, map[string]any{
			"profiles":          profiles,
			"bot_mode_protocol": true,
			"install_id":        readOrCreateInstallID(hh),
		})
	})
}

func readOrCreateInstallID(hh string) string {
	path := filepath.Join(hh, "install_id")
	if b, err := os.ReadFile(path); err == nil {
		if id := strings.TrimSpace(string(b)); id != "" {
			return id
		}
	}
	var buf [16]byte
	_, _ = rand.Read(buf[:])
	id := hex.EncodeToString(buf[:])
	_ = os.MkdirAll(hh, 0o755)
	_ = os.WriteFile(path, []byte(id+"\n"), 0o600)
	return id
}
