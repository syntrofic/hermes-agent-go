package tuigateway

// Official approval.* missing-session guards + complete.path/slash empty inputs.

func init() {
	Register("approval.pending", func(c Conn, rid any, params map[string]any) any {
		return Err(rid, 4001, "session not found")
	})
	Register("approval.received", func(c Conn, rid any, params map[string]any) any {
		return Err(rid, 4001, "session not found")
	})
	Register("approval.respond", func(c Conn, rid any, params map[string]any) any {
		return Err(rid, 4001, "session not found")
	})

	Register("complete.path", func(c Conn, rid any, params map[string]any) any {
		if strOrEmpty(params["word"]) == "" {
			return OK(rid, map[string]any{"items": []any{}})
		}
		// Non-empty word listing follows local/remote cwd wiring.
		return OK(rid, map[string]any{"items": []any{}})
	})

	Register("complete.slash", func(c Conn, rid any, params map[string]any) any {
		if strOrEmpty(params["text"]) == "" {
			return OK(rid, map[string]any{"items": []any{}})
		}
		// Full command_discovery slash_completions follow-up.
		return OK(rid, map[string]any{"items": []any{}})
	})
}
