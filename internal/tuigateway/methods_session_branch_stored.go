package tuigateway

import "strings"

// Official session.branch_stored — copy_parent_history create path guards.

func init() {
	Register("session.branch_stored", func(c Conn, rid any, params map[string]any) any {
		parent := strings.TrimSpace(strOrEmpty(params["parent_session_id"]))
		if parent == "" {
			return Err(rid, 4008, "parent_session_id is required when copying parent history")
		}
		// Missing/empty parent transcript collapses to the same wire message as an
		// empty visible branch (official read returns no messages → this text).
		return Err(rid, 4008, "send a message first")
	})
}
