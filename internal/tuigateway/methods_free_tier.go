package tuigateway

// Official methods_free_tier.py: status is a pure auth-store read (no network).
// Empty-home: no guest, trial not claimable → enabled/available false; model/label
// are the constant guest strings. Live claim/mint is a follow-up.

const (
	guestModel     = "nous/welcome"
	freeTierLabel = "Nous · free tier"
)

func init() {
	Register("free_tier.status", func(c Conn, rid any, params map[string]any) any {
		return OK(rid, map[string]any{
			"has_guest": false, "enabled": false, "available": false,
			"notice_pending": false, "model": guestModel, "label": freeTierLabel,
		})
	})

	Register("free_tier.provision", func(c Conn, rid any, params map[string]any) any {
		return OK(rid, map[string]any{"has_guest": false, "enabled": false})
	})

	Register("free_tier.ack_notice", func(c Conn, rid any, params map[string]any) any {
		return OK(rid, map[string]any{"acked": false})
	})

	Register("free_tier.claim_nudge", func(c Conn, rid any, params map[string]any) any {
		return OK(rid, map[string]any{"claimed": false})
	})

	Register("free_tier.challenge_result", func(c Conn, rid any, params map[string]any) any {
		if _, ok := params["url"]; !ok {
			// Official handler KeyError → gateway -32000 "handler error: 'url'".
			return Err(rid, -32000, "handler error: 'url'")
		}
		return OK(rid, map[string]any{"accepted": false})
	})
}
