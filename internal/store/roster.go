package store

import (
	"strings"
	"time"
)

func (db *DB) rosterLine(id string, preview any, started, active, count any, title string) map[string]any {
	var message string
	if e := db.SQL.QueryRow(`SELECT content FROM messages WHERE session_id=? AND active=1 AND role IN ('user','assistant')
  AND coalesce(json_extract(CASE WHEN json_valid(display_metadata) THEN display_metadata ELSE '{}' END,'$.model_only'),0)=0
  ORDER BY timestamp DESC,id DESC LIMIT 1`, id).Scan(&message); e == nil {
		message = strings.Join(strings.Fields(message), " ")
		if chars := []rune(message); len(chars) > 80 {
			message = string(chars[:80]) + "..."
		}
		if message != "" {
			preview = message
		}
	}
	row := map[string]any{"id": id, "title": title, "preview": preview, "started_at": started, "last_active": active, "message_count": count}
	var visible int
	if db.SQL.QueryRow(`SELECT count(*) FROM (SELECT DISTINCT display_order FROM messages m
  WHERE session_id=? AND (active=1 OR compacted=1)
  AND coalesce(json_extract(CASE WHEN json_valid(display_metadata) THEN display_metadata ELSE '{}' END,'$.model_only'),0)=0
  AND NOT (m.role='tool' AND m.message_uid IS NOT NULL AND EXISTS (
    SELECT 1 FROM messages o WHERE o.session_id=m.session_id AND o.timestamp=m.timestamp AND o.message_uid=m.message_uid
    AND o.role='tool' AND o.active=0 AND o.compacted=1 AND o.display_order<m.display_order
    AND coalesce(json_extract(CASE WHEN json_valid(o.display_metadata) THEN o.display_metadata ELSE '{}' END,'$.model_only'),0)=0)))`, id).Scan(&visible) == nil {
		row["live_message_count"] = visible
	}
	return row
}

// RosterSessions reads previews independently. A background worker never
// displaces the most recent human chat, or the canonical Bot Chat identity.
func (db *DB) RosterSessions(worker func(string) bool) (last, background, canonical map[string]any) {
	page, e := db.ListDashboardSessions(DashboardListOpts{Limit: 20, Order: "recent", Now: float64(time.Now().Unix())})
	if e == nil {
		for _, s := range page.Sessions {
			id, _ := s["id"].(string)
			title, _ := s["title"].(string)
			source, _ := s["source"].(string)
			if worker(source) {
				if background == nil {
					background = map[string]any{"id": id, "title": title, "source": strings.ToLower(strings.TrimSpace(source)), "last_active": s["last_active"]}
				}
			} else if last == nil {
				last = db.rosterLine(id, s["preview"], s["started_at"], s["last_active"], s["message_count"], title)
			}
			if last != nil && background != nil {
				break
			}
		}
	}
	var root, source, title string
	var started, active float64
	var count int
	if db.SQL.QueryRow("SELECT id,source FROM sessions WHERE title='Bot Chat' AND archived=0 LIMIT 1").Scan(&root, &source) != nil || worker(source) {
		return
	}
	tip := db.lineageTip(root)
	if db.SQL.QueryRow("SELECT coalesce(title,''),started_at,coalesce(last_activity_at,started_at),message_count FROM sessions WHERE id=?", tip).Scan(&title, &started, &active, &count) == nil {
		canonical = db.rosterLine(tip, "", started, active, count, title)
		canonical["id"], canonical["resolved_id"], canonical["root_title"] = root, tip, "Bot Chat"
	}
	return
}
