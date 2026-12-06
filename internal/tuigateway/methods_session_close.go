package tuigateway

// Official session.close + session.interrupt — missing-session paths.
// Live close/interrupt (after create) land when create/resume merge.

func init() {
	Register("session.close", func(c Conn, rid any, params map[string]any) any {
		// _pop_session_by_id miss → closed false, empty messages.
		return OK(rid, map[string]any{"closed": false, "messages": []any{}})
	})

	Register("session.interrupt", func(c Conn, rid any, params map[string]any) any {
		return Err(rid, 4001, "session not found")
	})
}
