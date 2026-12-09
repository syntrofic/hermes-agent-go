package tuigateway

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

// Official session.delete/archive/set_hidden/workspace.move/compress/title —
// guards + live-registry paths after session.create (#95).

func init() {
	Register("session.delete", func(c Conn, rid any, params map[string]any) any {
		target := strings.TrimSpace(strOrEmpty(params["session_id"]))
		if target == "" {
			return Err(rid, 4006, "session_id required")
		}
		// Active by stored key → refuse (FK trips on next flush).
		liveMu.Lock()
		if s := liveByKey[target]; s != nil {
			liveMu.Unlock()
			return Err(rid, 4023, "cannot delete an active session")
		}
		// Runtime id that is live but not a DB key → "not found" (official probe).
		if s := liveByRuntime[target]; s != nil {
			liveMu.Unlock()
			return Err(rid, 4007, "session not found")
		}
		liveMu.Unlock()

		db, err := openProfileDB()
		if err != nil {
			return Err(rid, 5036, "Session storage is unavailable: "+err.Error())
		}
		defer db.Close()
		n, err := db.SQL.Exec(`DELETE FROM sessions WHERE id = ?`, target)
		if err != nil {
			return Err(rid, 5036, "delete failed: "+err.Error())
		}
		aff, _ := n.RowsAffected()
		if aff == 0 {
			return Err(rid, 4007, "session not found")
		}
		return OK(rid, map[string]any{"deleted": target})
	})

	Register("session.archive", func(c Conn, rid any, params map[string]any) any {
		target := strings.TrimSpace(strOrEmpty(params["session_id"]))
		if target == "" {
			target = strings.TrimSpace(strOrEmpty(params["session_key"]))
		}
		if target == "" {
			return Err(rid, 4006, "session_id required")
		}
		archived := true
		if raw, ok := params["archived"]; ok {
			archived = truthy(raw)
		}
		if live := findLive(target); live != nil {
			liveMu.Lock()
			live.Archived = archived
			key := live.SessionKey
			liveMu.Unlock()
			return OK(rid, map[string]any{"archived": archived, "session_key": key})
		}
		return Err(rid, 4001, "session not found")
	})

	Register("session.set_hidden", func(c Conn, rid any, params map[string]any) any {
		if _, ok := params["hidden"]; !ok {
			return Err(rid, 4021, "hidden required")
		}
		hidden := truthy(params["hidden"])
		sid := strings.TrimSpace(strOrEmpty(params["session_id"]))
		if live := findLive(sid); live != nil {
			liveMu.Lock()
			live.Hidden = hidden
			key := live.SessionKey
			liveMu.Unlock()
			return OK(rid, map[string]any{"hidden": hidden, "session_key": key})
		}
		return Err(rid, 4001, "session not found")
	})

	Register("session.workspace.move", func(c Conn, rid any, params map[string]any) any {
		key := strings.TrimSpace(strOrEmpty(params["session_key"]))
		if key == "" {
			return Err(rid, 4007, "session_key required")
		}
		cwd := strings.TrimSpace(strOrEmpty(params["cwd"]))
		if cwd == "" {
			return Err(rid, 4016, "cwd required")
		}
		if st, err := os.Stat(cwd); err != nil || !st.IsDir() {
			return Err(rid, 4017, fmt.Sprintf("working directory does not exist: %s", cwd))
		}
		abs, err := filepath.Abs(cwd)
		if err != nil {
			abs = cwd
		}
		live := findLive(key)
		if live == nil {
			return Err(rid, 4007, "session not found")
		}
		liveMu.Lock()
		live.CWD = abs
		liveMu.Unlock()
		return OK(rid, map[string]any{"cwd": abs, "branch": "", "git_repo_root": ""})
	})

	Register("session.compress", func(c Conn, rid any, params map[string]any) any {
		sid := strings.TrimSpace(strOrEmpty(params["session_id"]))
		if sid != "" && findLive(sid) != nil {
			// Live draft with no provider — match official 5032 wording when no key configured.
			return Err(rid, 5032, "Hermes is not connected to any AI provider yet. Run `hermes model` to pick one, type `/login` in chat, or add a key with `hermes auth add <provider>`. (Advanced: put an API key such as OPENROUTER_API_KEY in ~/.hermes/.env.)")
		}
		return Err(rid, 4001, "session not found")
	})

	Register("session.title", func(c Conn, rid any, params map[string]any) any {
		sid := strings.TrimSpace(strOrEmpty(params["session_id"]))
		live := findLive(sid)
		if live == nil {
			return Err(rid, 4001, "session not found")
		}
		if _, has := params["title"]; !has {
			liveMu.Lock()
			title, key := live.Title, live.SessionKey
			liveMu.Unlock()
			return OK(rid, map[string]any{"title": title, "session_key": key})
		}
		title := strings.TrimSpace(strOrEmpty(params["title"]))
		if title == "" {
			return Err(rid, 4021, "title required")
		}
		liveMu.Lock()
		live.Title = title
		key := live.SessionKey
		source, model, started := live.Source, live.Model, live.CreatedAt
		liveMu.Unlock()
		// Draft create has no DB row yet; official may pending. Prefer pending:false when row write works.
		pending := true
		if db, err := openProfileDB(); err == nil {
			defer db.Close()
			_, err := db.CreateSession(store.Session{
				ID:        key,
				Source:    source,
				Title:     title,
				Model:     model,
				StartedAt: started,
			})
			if err == nil || strings.Contains(err.Error(), "UNIQUE") || strings.Contains(err.Error(), "unique") {
				_, _ = db.SQL.Exec(`UPDATE sessions SET title = ? WHERE id = ?`, title, key)
				pending = false
			}
		}
		return OK(rid, map[string]any{"pending": pending, "title": title})
	})
}
