package tuigateway

import "strings"

// Official methods_subagents.py: list/roster/interrupt/tail guards and empty
// roster. Live owned-child projections follow session.create + spawn registry.

const msgSubagentSession = "session not found or not owned by this transport"

func init() {
	Register("subagent.list", func(c Conn, rid any, params map[string]any) any {
		return Err(rid, 4001, msgSubagentSession)
	})

	Register("subagent.roster", func(c Conn, rid any, params map[string]any) any {
		// No live work owners → empty sessions (unknown profile also empty).
		return OK(rid, map[string]any{"sessions": []any{}})
	})

	Register("subagent.interrupt", func(c Conn, rid any, params map[string]any) any {
		if strings.TrimSpace(strOrEmpty(params["subagent_id"])) == "" {
			return Err(rid, 4000, "subagent_id required")
		}
		return Err(rid, 4001, msgSubagentSession)
	})

	Register("subagent.tail", func(c Conn, rid any, params map[string]any) any {
		if strings.TrimSpace(strOrEmpty(params["subagent_id"])) == "" {
			return Err(rid, 4000, "subagent_id required")
		}
		return Err(rid, 4001, msgSubagentSession)
	})
}
