package tuigateway

import "strings"

// Official preview.restart, subscription.preview, prompt.submit/btw/background —
// missing-session / invalid-params guards. Live paths follow session.create.

func init() {
	Register("preview.restart", func(c Conn, rid any, params map[string]any) any {
		return Err(rid, 4001, "session not found")
	})

	Register("subscription.preview", func(c Conn, rid any, params map[string]any) any {
		tier := strings.TrimSpace(strOrEmpty(params["subscription_type_id"]))
		if tier == "" {
			// _billing_invalid: result envelope, not JSON-RPC error.
			return OK(rid, map[string]any{
				"ok":      false,
				"error":   "invalid_request",
				"message": "subscription_type_id is required",
			})
		}
		return OK(rid, map[string]any{
			"ok":      false,
			"error":   "error",
			"message": "billing unavailable",
		})
	})

	Register("prompt.submit", func(c Conn, rid any, params map[string]any) any {
		return Err(rid, 4001, "session not found")
	})
	Register("prompt.btw", func(c Conn, rid any, params map[string]any) any {
		return Err(rid, 4001, "session not found")
	})
	Register("prompt.background", func(c Conn, rid any, params map[string]any) any {
		return Err(rid, 4001, "session not found")
	})
}
