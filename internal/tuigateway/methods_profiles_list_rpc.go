package tuigateway

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/profiledesc"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func profilesListHomeDir() string { return home.RootForEnvHome(hermesHomeDir(), hermesHomeDir()) }
func profileRosterRow(name, dir string, sessions bool) map[string]any {
	info := profiledesc.ReadInfo(dir)
	row := map[string]any{"name": name, "path": dir, "is_default": name == "default", "description": "", "display_name": "", "previous_names": []any{}, "skill_count": len(profiledesc.SkillNames(dir)), "has_avatar": profiledesc.HasAvatar(dir), "ui_meta_revisions": profiledesc.Revisions(info), "model": nil, "provider": nil}
	for _, key := range []string{"description", "display_name"} {
		if s, ok := info[key].(string); ok {
			row[key] = strings.TrimSpace(s)
		}
	}
	if previous, ok := info["previous_names"].([]any); ok {
		row["previous_names"] = previous
	}
	if ui, ok := info["ui_meta"].(map[string]any); ok && len(ui) > 0 {
		row["ui_meta"] = ui
	}
	if path := filepath.Join(dir, "config.yaml"); profileFile(path) {
		if cfg, e := config.LoadUser(path); e == nil && cfg != nil {
			model := profileString(cfg, "model", "default")
			if model == "" {
				model = profileString(cfg, "model", "model")
			}
			if model == "" {
				model = profileString(cfg, "model")
			}
			if model != "" {
				row["model"] = model
			}
			if provider := profileString(cfg, "model", "provider"); provider != "" {
				row["provider"] = provider
			}
		}
	}
	if sessions {
		row["last_session"], row["worker_session"], row["canonical_session"] = nil, nil, nil
		path := store.DefaultPath(dir)
		if profileFile(path) && profileFile(path+"-wal") && profileFile(path+"-shm") && store.InitializedSessionStore(path) {
			if db, e := store.OpenReadOnly(path); e == nil {
				last, worker, canonical := db.RosterSessions(deniedSource)
				db.Close()
				if last != nil {
					row["last_session"] = last
				}
				if worker != nil {
					row["worker_session"] = worker
				}
				if canonical != nil {
					row["canonical_session"] = canonical
				}
			}
		}
	}
	return row
}

func init() {
	Register("profiles.list", func(c Conn, id any, p map[string]any) any {
		if c.OwnerCapabilities != nil {
			return refused(id, "permission_denied", "")
		}
		root := profilesListHomeDir()
		include := TruthyDefault(p["include_sessions"], true)
		rows := []any{profileRosterRow("default", root, include)}
		dir := filepath.Join(root, "profiles")
		if st, e := os.Lstat(dir); e == nil && st.IsDir() {
			entries, _ := os.ReadDir(dir)
			for _, entry := range entries {
				name := entry.Name()
				path := filepath.Join(dir, name)
				if !entry.IsDir() || !home.ProfileIDRe.MatchString(name) || name == "default" || !home.NamedProfileIsLive(path) {
					continue
				}
				rows = append(rows, profileRosterRow(name, path, include))
			}
		}
		return OK(id, map[string]any{"profiles": rows, "bot_mode_protocol": true, "install_id": readOrCreateInstallID(root)})
	})
}

var installIDLock sync.Mutex

func readOrCreateInstallID(dir string) string {
	installIDLock.Lock()
	defer installIDLock.Unlock()
	path := filepath.Join(dir, "install_id")
	if !profileFile(path) {
		return ""
	}
	if data, e := os.ReadFile(path); e == nil {
		return strings.TrimSpace(string(data))
	}
	var seed [16]byte
	if _, e := rand.Read(seed[:]); e != nil {
		return ""
	}
	id := hex.EncodeToString(seed[:])
	if os.MkdirAll(dir, 0700) != nil {
		return ""
	}
	file, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return ""
	}
	_, e = file.WriteString(id + "\n")
	if file.Close() != nil || e != nil {
		return ""
	}
	return id
}
