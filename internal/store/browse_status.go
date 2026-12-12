package store

import "strings"

// LifecycleStatuses classifies only the final ledger row per session. An
// assistant with pending tool calls has not finished its turn.
func (db *DB) LifecycleStatuses(entries []ListEntry) (map[string]string, error) {
	status := make(map[string]string, len(entries))
	for len(entries) > 0 {
		n := min(900, len(entries))
		ids := make([]any, 0, n)
		for _, e := range entries[:n] {
			status[e.ID] = "empty"
			ids = append(ids, e.ID)
		}
		entries = entries[n:]
		rows, err := db.SQL.Query(`SELECT m.session_id,m.role,m.tool_calls IS NOT NULL,COALESCE(m.finish_reason,'')
			FROM messages m JOIN (
				SELECT MAX(id) AS last_id FROM messages WHERE session_id IN (`+placeholders(n)+`) GROUP BY session_id
			) latest ON m.id=latest.last_id`, ids...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id, role, reason string
			var calls bool
			if err := rows.Scan(&id, &role, &calls, &reason); err != nil {
				rows.Close()
				return nil, err
			}
			role = strings.ToLower(strings.TrimSpace(role))
			reason = strings.ToLower(strings.TrimSpace(reason))
			switch {
			case reason == "error" || reason == "agent_error" || reason == "content_filter":
				status[id] = "error"
			case reason == "interrupted" || role == "user" || role == "tool" || (role == "assistant" && calls):
				status[id] = "interrupted"
			default:
				status[id] = "complete"
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return status, nil
}
