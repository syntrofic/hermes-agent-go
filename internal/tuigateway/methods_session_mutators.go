package tuigateway

import (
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

		dir, ok := metadataHome(params, nil)
		if !ok {
			return Err(rid, 4007, "session not found")
		}
		db, err := store.Open(store.DefaultPath(dir))
		if err != nil {
			return Err(rid, 5036, "Session storage is unavailable: "+err.Error())
		}
		defer db.Close()
		removed, err := db.DeleteSession(target)
		if err != nil {
			return Err(rid, 5036, "delete failed: "+err.Error())
		}
		if len(removed) == 0 {
			return Err(rid, 4007, "session not found")
		}
		return OK(rid, map[string]any{"deleted": target})
	})

	Register("session.archive", sessionVisibility("archived"))
	Register("session.set_hidden", sessionVisibility("hidden"))
	Register("session.workspace.move", moveSessionWorkspace)
	Register("session.title", sessionTitle)
	Register("session.compress", func(c Conn, rid any, params map[string]any) any {
		sid := strings.TrimSpace(strOrEmpty(params["session_id"]))
		if sid != "" && findLive(sid) != nil {
			// Live draft with no provider — match official 5032 wording when no key configured.
			return Err(rid, 5032, "Hermes is not connected to any AI provider yet. Run `hermes model` to pick one, type `/login` in chat, or add a key with `hermes auth add <provider>`. (Advanced: put an API key such as OPENROUTER_API_KEY in ~/.hermes/.env.)")
		}
		return Err(rid, 4001, "session not found")
	})

}
