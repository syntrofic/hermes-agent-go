package tuigateway

import "github.com/syntrofic/hermes-agent-go/internal/codingctx"

// Official methods_session.py project.facts: the system prompt's coding-context
// detection for a cwd; null when not a code workspace or detection raises.

func init() {
	Register("project.facts", func(c Conn, rid any, params map[string]any) any {
		var cwd string
		switch v := params["cwd"].(type) {
		case nil:
		case string:
			cwd = v
		default:
			if PyTruthy(v) { // Path(<non-str>) raises TypeError → logged, facts null
				return OK(rid, map[string]any{"facts": nil})
			}
		}
		facts, err := codingctx.ProjectFactsFor(cwd)
		if err != nil || facts == nil {
			return OK(rid, map[string]any{"facts": nil})
		}
		return OK(rid, map[string]any{"facts": facts})
	})
}
