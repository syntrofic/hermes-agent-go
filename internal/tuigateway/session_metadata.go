package tuigateway

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/syntrofic/hermes-agent-go/internal/gitprobe"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

// Serialize draft metadata and the first persistence of a draft. liveMu is
// never held across file or SQLite I/O.
var draftWriteMu sync.Mutex

func metadataHome(p map[string]any, s *liveSession) (string, bool) {
	if s != nil {
		liveMu.Lock()
		dir := s.ProfileHome
		liveMu.Unlock()
		if dir != "" {
			return dir, true
		}
	}
	return projectHome(strings.TrimSpace(strOrEmpty(p["profile"])))
}

func sessionVisibility(field string) Handler {
	return func(c Conn, id any, p map[string]any) any {
		if _, ok := p[field]; field == "hidden" && !ok {
			return Err(id, 4021, "hidden required")
		}
		target := strings.TrimSpace(strOrEmpty(p["session_id"]))
		if field == "archived" && target == "" {
			target = strings.TrimSpace(strOrEmpty(p["session_key"]))
			if target == "" {
				return Err(id, 4006, "session_id required")
			}
		}
		value := truthy(p[field])
		if _, ok := p[field]; !ok && field == "archived" {
			value = true
		}
		draftWriteMu.Lock()
		defer draftWriteMu.Unlock()
		liveMu.Lock()
		s := liveByRuntime[target]
		key := target
		if s != nil {
			key = s.SessionKey
		}
		liveMu.Unlock()
		dir, ok := metadataHome(p, s)
		if !ok || key == "" {
			return Err(id, 4001, "session not found")
		}
		db, err := store.Open(store.DefaultPath(dir))
		if err != nil {
			return Err(id, 5007, err.Error())
		}
		defer db.Close()
		if s == nil {
			key, ok, err = db.ResolveID(target)
			if err != nil {
				return Err(id, 5007, err.Error())
			}
			if !ok {
				return Err(id, 4001, "session not found")
			}
		}
		var archived, hidden *bool
		if field == "archived" {
			archived = &value
		} else {
			hidden = &value
		}
		ids, err := db.SetSessionVisibility(key, archived, hidden)
		if err != nil {
			return Err(id, 5007, err.Error())
		}
		if s == nil && len(ids) == 0 {
			return Err(id, 4001, "session not found")
		}
		liveMu.Lock()
		update := func(l *liveSession) {
			if l == nil || l.ProfileHome != "" && l.ProfileHome != dir {
				return
			}
			if field == "archived" {
				l.Archived = value
				l.pendingArchive = len(ids) == 0
			} else {
				l.Hidden = value
				l.pendingHidden = len(ids) == 0
			}
		}
		update(s)
		for _, sid := range ids {
			update(liveByKey[sid])
		}
		liveMu.Unlock()
		return OK(id, map[string]any{field: value, "session_key": key})
	}
}

// Called under draftWriteMu. Apply only pending values so a reopened session
// cannot overwrite an archive or sidebar change made in a different client.
func ensureDraft(db *store.DB, s *liveSession) error {
	liveMu.Lock()
	row := store.Session{ID: s.SessionKey, Source: s.Source, CreatedSource: s.Source, Title: s.Title, Model: s.Model, StartedAt: s.CreatedAt, CWD: s.CWD}
	var archived, hidden *bool
	if s.pendingArchive {
		v := s.Archived
		archived = &v
	}
	if s.pendingHidden {
		v := s.Hidden
		hidden = &v
	}
	liveMu.Unlock()
	if _, found, err := db.LookupSession(row.ID); err != nil {
		return err
	} else if !found {
		if _, err := db.CreateSession(row); err != nil {
			return err
		}
		if _, _, err := db.UpdateSessionCWD(row.ID, row.CWD, "", "", false); err != nil {
			return err
		}
	}
	if archived != nil || hidden != nil {
		if _, err := db.SetSessionVisibility(row.ID, archived, hidden); err != nil {
			return err
		}
		liveMu.Lock()
		s.pendingArchive, s.pendingHidden = false, false
		liveMu.Unlock()
	}
	return nil
}

func moveSessionWorkspace(c Conn, id any, p map[string]any) any {
	key := strings.TrimSpace(strOrEmpty(p["session_key"]))
	if key == "" {
		return Err(id, 4007, "session_key required")
	}
	raw := strings.TrimSpace(strOrEmpty(p["cwd"]))
	if raw == "" {
		return Err(id, 4016, "cwd required")
	}
	path, err := filepath.Abs(expandUser(raw))
	if st, e := os.Stat(path); e != nil || err != nil || !st.IsDir() {
		return Err(id, 4017, fmt.Sprintf("working directory does not exist: %s", raw))
	}
	branch, root := gitprobe.LocalMeta(path)
	draftWriteMu.Lock()
	defer draftWriteMu.Unlock()
	liveMu.Lock()
	s := liveByKey[key]
	liveMu.Unlock()
	dir, ok := metadataHome(p, s)
	if !ok {
		return Err(id, 4007, "session not found")
	}
	db, err := store.Open(store.DefaultPath(dir))
	if err != nil {
		return Err(id, 5007, err.Error())
	}
	defer db.Close()
	if _, exists, e := db.UpdateSessionCWD(key, path, branch, root, true); e != nil {
		return Err(id, 5007, "move failed: "+e.Error())
	} else if !exists && s == nil {
		return Err(id, 4007, "session not found")
	}
	out := map[string]any{"cwd": path, "branch": branch, "git_repo_root": root}
	if s != nil {
		liveMu.Lock()
		s.CWD = path
		sid := s.RuntimeID
		liveMu.Unlock()
		if c.transport != nil {
			_ = c.emit(sid, "session.info", out)
		}
	}
	return OK(id, out)
}

func sessionTitle(c Conn, id any, p map[string]any) any {
	sid := strings.TrimSpace(strOrEmpty(p["session_id"]))
	draftWriteMu.Lock()
	defer draftWriteMu.Unlock()
	s := findLive(sid)
	if s == nil {
		return Err(id, 4001, "session not found")
	}
	dir, _ := metadataHome(p, s)
	db, err := store.Open(store.DefaultPath(dir))
	if err != nil {
		return Err(id, 5007, err.Error())
	}
	defer db.Close()
	liveMu.Lock()
	title, key := s.Title, s.SessionKey
	liveMu.Unlock()
	_, write := p["title"]
	pending := false
	if write {
		title = strings.TrimSpace(strOrEmpty(p["title"]))
		if title == "" {
			return Err(id, 4021, "title required")
		}
		title, err = store.SanitizeTitle(title)
		if err == nil {
			err = ensureDraft(db, s)
		}
		if err == nil {
			_, err = db.SetUserTitle(key, title)
		}
		if err != nil {
			var invalid *store.TitleError
			if errors.As(err, &invalid) {
				return Err(id, 4022, err.Error())
			}
			return Err(id, 5007, err.Error())
		}
		stored, e := db.GetTitle(key)
		if e != nil {
			return Err(id, 5007, e.Error())
		}
		if stored != "" {
			title = stored
		} else {
			pending = true
		}
	} else if stored, e := db.GetTitle(key); e == nil && stored != "" {
		title = stored
	}
	liveMu.Lock()
	s.Title = title
	liveMu.Unlock()
	if c.transport != nil {
		_ = c.emit(sid, "session.info", map[string]any{"session_key": key, "title": title})
	}
	if write {
		return OK(id, map[string]any{"pending": pending, "title": title})
	}
	return OK(id, map[string]any{"session_key": key, "title": title})
}
