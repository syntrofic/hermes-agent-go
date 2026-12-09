package tuigateway

import (
	"encoding/json"
	"os"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

// Official INTERNAL_LISTING_SOURCES (persistence.conversation.sessions).
var listingDenySources = map[string]struct{}{
	"kanban": {}, "tool": {}, "oneshot": {},
}

func init() {
	Register("session.list", func(c Conn, rid any, params map[string]any) any {
		db, err := openProfileDB()
		if err != nil {
			return Err(rid, 5006, "Session storage is unavailable: "+err.Error())
		}
		defer db.Close()
		if title := strings.TrimSpace(strOrEmpty(params["title"])); title != "" {
			return OK(rid, map[string]any{"sessions": listByExactTitle(db, title)})
		}
		limit := intParam(params, "limit", 200)
		if limit <= 0 {
			limit = 200
		}
		includeHidden := truthy(params["include_hidden"])
		rows, err := listSessions(db, limit, includeHidden)
		if err != nil {
			return Err(rid, 5006, err.Error())
		}
		return OK(rid, map[string]any{"sessions": rows})
	})

	Register("session.most_recent", func(c Conn, rid any, params map[string]any) any {
		db, err := openProfileDB()
		if err != nil {
			return OK(rid, map[string]any{"session_id": nil})
		}
		defer db.Close()
		row, ok := mostRecentHuman(db)
		if !ok {
			return OK(rid, map[string]any{"session_id": nil})
		}
		return OK(rid, row)
	})

	Register("session.active_list", func(c Conn, rid any, params map[string]any) any {
		liveMu.Lock()
		out := make([]any, 0, len(liveByRuntime))
		for _, s := range liveByRuntime {
			out = append(out, map[string]any{
				"current":       false,
				"id":            s.RuntimeID,
				"last_active":   s.CreatedAt,
				"message_count": len(s.History),
				"model":         s.Model,
				"preview":       "",
				"session_key":   s.SessionKey,
				"started_at":    s.CreatedAt,
				"status":        "starting",
				"title":         s.Title,
			})
		}
		liveMu.Unlock()
		return OK(rid, map[string]any{"sessions": out})
	})
}

func openProfileDB() (*store.DB, error) {
	hh := os.Getenv("HERMES_HOME")
	if hh == "" {
		if home := os.Getenv("HOME"); home != "" {
			hh = home + "/.hermes"
		}
	}
	return store.Open(store.DefaultPath(hh))
}

func truthy(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	case int:
		return x != 0
	case json.Number:
		f, err := x.Float64()
		return err == nil && f != 0
	case string:
		s := strings.ToLower(strings.TrimSpace(x))
		return s == "1" || s == "true" || s == "yes" || s == "on"
	default:
		return false
	}
}

func intParam(params map[string]any, key string, def int) int {
	v, ok := params[key]
	if !ok || v == nil {
		return def
	}
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			return def
		}
		return int(i)
	default:
		return def
	}
}

func deniedSource(src string) bool {
	_, ok := listingDenySources[strings.ToLower(strings.TrimSpace(src))]
	return ok
}

func autoResumeDenied(src string) bool {
	s := strings.ToLower(strings.TrimSpace(src))
	return deniedSource(s) || s == "unknown"
}

func listSessions(db *store.DB, limit int, includeHidden bool) ([]any, error) {
	rows, err := db.SQL.Query(`
SELECT id, COALESCE(title, ''), COALESCE(source, ''), started_at, COALESCE(message_count, 0),
       COALESCE(hidden, 0)
FROM sessions
WHERE COALESCE(archived, 0) = 0
ORDER BY COALESCE(last_activity_at, started_at) DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []any{}
	for rows.Next() {
		var id, title, source string
		var started float64
		var msgCount, hidden int
		if err := rows.Scan(&id, &title, &source, &started, &msgCount, &hidden); err != nil {
			return nil, err
		}
		if deniedSource(source) {
			continue
		}
		if hidden != 0 && !includeHidden {
			continue
		}
		out = append(out, sessionSummary(id, title, source, started, msgCount))
		if len(out) >= limit {
			break
		}
	}
	return out, rows.Err()
}

func listByExactTitle(db *store.DB, title string) []any {
	var id, src, titleOut string
	var started float64
	var msgCount, archived int
	err := db.SQL.QueryRow(`
SELECT id, COALESCE(title, ''), COALESCE(source, ''), started_at, COALESCE(message_count, 0),
       COALESCE(archived, 0)
FROM sessions WHERE title = ? ORDER BY COALESCE(last_activity_at, started_at) DESC LIMIT 1`, title).
		Scan(&id, &titleOut, &src, &started, &msgCount, &archived)
	if err != nil || archived != 0 || deniedSource(src) {
		return []any{}
	}
	// Exact-title path includes tip resolved_id + live_message_count (bulk list omits the latter).
	live := 0
	_ = db.SQL.QueryRow(`SELECT COUNT(*) FROM messages WHERE session_id = ? AND COALESCE(active, 1) = 1`, id).Scan(&live)
	row := sessionSummary(id, titleOut, src, started, msgCount)
	row["resolved_id"] = id
	row["live_message_count"] = live
	return []any{row}
}

func mostRecentHuman(db *store.DB) (map[string]any, bool) {
	rows, err := db.SQL.Query(`
SELECT id, COALESCE(title, ''), COALESCE(source, ''), started_at
FROM sessions
WHERE COALESCE(archived, 0) = 0 AND COALESCE(hidden, 0) = 0
ORDER BY COALESCE(last_activity_at, started_at) DESC, id`)
	if err != nil {
		return nil, false
	}
	defer rows.Close()
	for rows.Next() {
		var id, title, source string
		var started float64
		if err := rows.Scan(&id, &title, &source, &started); err != nil {
			return nil, false
		}
		if autoResumeDenied(source) {
			continue
		}
		return map[string]any{
			"session_id": id,
			"title":      title,
			"started_at": started,
			"source":     source,
		}, true
	}
	return nil, false
}

func sessionSummary(id, title, source string, started float64, msgCount int) map[string]any {
	return map[string]any{
		"id":               id,
		"title":            title,
		"preview":          "",
		"started_at":       started,
		"message_count":    msgCount,
		"source":           source,
		"_lineage_root_id": nil,
	}
}
