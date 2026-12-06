package tuigateway

// Official approval.* missing-session guards (#115). Live approval queues follow-up.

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
}
