package tuigateway

import "strings"

// Official session.status/history/save/activate/undo/cwd.set/branch*/usage/
// context_breakdown/steer/redirect — missing-session and required-param guards.
// Live paths follow session.create (#95).

func init() {
	miss := func(c Conn, rid any, params map[string]any) any {
		return Err(rid, 4001, "session not found")
	}
	for _, m := range []string{
		"session.status", "session.history", "session.save", "session.activate",
		"session.undo", "session.cwd.set", "session.branch", "session.branch_whole",
		"session.usage", "session.context_breakdown",
	} {
		Register(m, miss)
	}

	Register("session.steer", func(c Conn, rid any, params map[string]any) any {
		if strings.TrimSpace(strOrEmpty(params["text"])) == "" {
			return Err(rid, 4002, "text is required")
		}
		return Err(rid, 4001, "session not found")
	})

	Register("session.redirect", func(c Conn, rid any, params map[string]any) any {
		if strings.TrimSpace(strOrEmpty(params["text"])) == "" {
			return Err(rid, 4002, "text is required")
		}
		return Err(rid, 4001, "session not found")
	})
}
