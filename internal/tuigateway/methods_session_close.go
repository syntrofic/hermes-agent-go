package tuigateway

import "strings"

// Official session.close + session.interrupt — live registry + missing-session paths.

func init() {
	Register("session.close", func(c Conn, rid any, params map[string]any) any {
		sid := strings.TrimSpace(strOrEmpty(params["session_id"]))
		if sid == "" {
			return OK(rid, map[string]any{"closed": false, "messages": []any{}})
		}
		liveMu.Lock()
		sess := liveByRuntime[sid]
		if sess == nil {
			sess = liveByKey[sid]
		}
		if sess == nil {
			liveMu.Unlock()
			return OK(rid, map[string]any{"closed": false, "messages": []any{}})
		}
		msgs := sess.History
		if msgs == nil {
			msgs = []any{}
		}
		delete(liveByRuntime, sess.RuntimeID)
		delete(liveByKey, sess.SessionKey)
		liveMu.Unlock()
		return OK(rid, map[string]any{"closed": true, "messages": msgs})
	})

	Register("session.interrupt", func(c Conn, rid any, params map[string]any) any {
		sid := strings.TrimSpace(strOrEmpty(params["session_id"]))
		if sid == "" {
			return Err(rid, 4001, "session not found")
		}
		if findLive(sid) == nil {
			return Err(rid, 4001, "session not found")
		}
		// No running turn in draft create; official still returns interrupted.
		return OK(rid, map[string]any{"status": "interrupted"})
	})
}
