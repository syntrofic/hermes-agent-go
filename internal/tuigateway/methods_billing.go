package tuigateway

import (
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/billing"
)

// Official methods_session.py billing / subscription / usage surface:
// structured result envelopes (not JSON-RPC errors). Fixtures via
// HERMES_DEV_BILLING_FIXTURE; empty home fail-opens like official.

func init() {
	Register("billing.state", func(c Conn, rid any, params map[string]any) any {
		return OK(rid, billing.SerializeState(billing.BuildState(), false))
	})

	Register("usage.bars", func(c Conn, rid any, params map[string]any) any {
		return OK(rid, billing.SerializeUsageUnavailable())
	})

	Register("subscription.state", func(c Conn, rid any, params map[string]any) any {
		return OK(rid, billing.SerializeSubscriptionLoggedOut())
	})

	Register("subscription.change", func(c Conn, rid any, params map[string]any) any {
		cancel, _ := params["cancel"].(bool)
		if !cancel && strings.TrimSpace(strOrEmpty(params["subscription_type_id"])) == "" {
			return OK(rid, billingInvalid("subscription_type_id or cancel is required", "invalid_request"))
		}
		return OK(rid, map[string]any{"ok": false, "error": "error", "message": "billing unavailable"})
	})

	Register("subscription.resume", func(c Conn, rid any, params map[string]any) any {
		return OK(rid, map[string]any{"ok": false, "error": "error", "message": "billing unavailable"})
	})

	Register("subscription.upgrade", func(c Conn, rid any, params map[string]any) any {
		if strings.TrimSpace(strOrEmpty(params["subscription_type_id"])) == "" {
			return OK(rid, billingInvalid("subscription_type_id is required", "invalid_request"))
		}
		return OK(rid, map[string]any{
			"ok": false, "error": "error", "message": "billing unavailable",
			"idempotency_key": idempotencyOrMint(params),
		})
	})

	Register("billing.charge", func(c Conn, rid any, params map[string]any) any {
		if params["amount_usd"] == nil {
			return OK(rid, billingInvalid("amount_usd is required", "invalid_request"))
		}
		return OK(rid, map[string]any{
			"ok": false, "error": "error", "message": "billing unavailable",
			"idempotency_key": idempotencyOrMint(params),
		})
	})

	Register("billing.charge_status", func(c Conn, rid any, params map[string]any) any {
		if strings.TrimSpace(strOrEmpty(params["charge_id"])) == "" {
			return OK(rid, billingInvalid("charge_id is required", "invalid_charge_id"))
		}
		return OK(rid, map[string]any{"ok": false, "error": "error", "message": "billing unavailable"})
	})

	Register("billing.auto_reload", func(c Conn, rid any, params map[string]any) any {
		if params["threshold"] == nil || params["top_up_amount"] == nil {
			return OK(rid, billingInvalid("threshold and top_up_amount are required", "invalid_request"))
		}
		return OK(rid, map[string]any{"ok": false, "error": "error", "message": "billing unavailable"})
	})

	Register("billing.keep_going_on_credits", func(c Conn, rid any, params map[string]any) any {
		if _, ok := params["enabled"].(bool); !ok {
			return OK(rid, billingInvalid("enabled (bool) is required", "invalid_request"))
		}
		return OK(rid, map[string]any{"ok": false, "error": "error", "message": "billing unavailable"})
	})

	Register("billing.step_up", func(c Conn, rid any, params map[string]any) any {
		// Live device flow is a follow-up; fail-open matches _billing_call + granted:false.
		return OK(rid, map[string]any{
			"ok": false, "error": "error", "message": "billing unavailable", "granted": false,
		})
	})
}

func billingInvalid(message, errorCode string) map[string]any {
	return map[string]any{"ok": false, "error": errorCode, "message": message}
}

func idempotencyOrMint(params map[string]any) string {
	if s := strings.TrimSpace(strOrEmpty(params["idempotency_key"])); s != "" {
		return s
	}
	return "00000000-0000-4000-8000-000000000000"
}
