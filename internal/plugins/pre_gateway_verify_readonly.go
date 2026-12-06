package plugins

import (
	"fmt"
	"strings"
)

// PreGatewayAction classifies a pre_gateway_dispatch return.
type PreGatewayAction int

const (
	PreGatewayIgnore PreGatewayAction = iota
	PreGatewaySkip
	PreGatewayRewrite
	PreGatewayAllow
)

// PreGatewayEffect is one interpreted pre_gateway_dispatch result.
type PreGatewayEffect struct {
	Action PreGatewayAction
	Reason any    // skip reason (any type; logged as-is)
	Text   string // rewrite text when Action==PreGatewayRewrite
}

// InterpretPreGatewayDispatchResult mirrors the per-result branch in
// _hm_pre_gateway_dispatch_hook (no event mutation / no invoke).
func InterpretPreGatewayDispatchResult(r any) PreGatewayEffect {
	m, ok := r.(map[string]any)
	if !ok {
		return PreGatewayEffect{Action: PreGatewayIgnore}
	}
	action, _ := m["action"].(string)
	switch action {
	case "skip":
		return PreGatewayEffect{Action: PreGatewaySkip, Reason: m["reason"]}
	case "rewrite":
		text, ok := m["text"].(string)
		if !ok {
			return PreGatewayEffect{Action: PreGatewayIgnore}
		}
		return PreGatewayEffect{Action: PreGatewayRewrite, Text: text}
	case "allow":
		return PreGatewayEffect{Action: PreGatewayAllow}
	default:
		return PreGatewayEffect{Action: PreGatewayIgnore}
	}
}

// PreGatewayDispatchOutcome is the aggregate of applying results in order.
type PreGatewayDispatchOutcome int

const (
	PreGatewayKeep PreGatewayDispatchOutcome = iota
	PreGatewayDrop
	PreGatewayRewritten
)

// ApplyPreGatewayDispatchResults walks results like the gateway hook loop:
// skip → drop; rewrite with str text → rewritten (stop); allow → keep (stop).
// Returns (outcome, newText, skipReason). Fixture-only — no MessageEvent.
func ApplyPreGatewayDispatchResults(results []any) (outcome PreGatewayDispatchOutcome, newText string, skipReason any) {
	for _, r := range results {
		eff := InterpretPreGatewayDispatchResult(r)
		switch eff.Action {
		case PreGatewaySkip:
			return PreGatewayDrop, "", eff.Reason
		case PreGatewayRewrite:
			return PreGatewayRewritten, eff.Text, nil
		case PreGatewayAllow:
			return PreGatewayKeep, "", nil
		}
	}
	return PreGatewayKeep, "", nil
}

// PreGatewayDispatchSkipInfo is the info log typography on skip.
func PreGatewayDispatchSkipInfo(reason any, platform, chat string) string {
	if platform == "" {
		platform = "unknown"
	}
	if chat == "" {
		chat = "unknown"
	}
	return fmt.Sprintf("pre_gateway_dispatch skip: reason=%v platform=%s chat=%s",
		reason, platform, chat)
}

// PreGatewayDispatchInvocationFailed is the warning when ainvoke_hook fails.
func PreGatewayDispatchInvocationFailed(errText string) string {
	return fmt.Sprintf("pre_gateway_dispatch invocation failed: %s", errText)
}

// ParsePreVerifyContinue is get_pre_verify_continue_message's per-result check
// (and shell _parse_pre_verify): continue|block + nonempty message/reason → continue message.
func ParsePreVerifyContinue(r any) (message string, ok bool) {
	m, isMap := r.(map[string]any)
	if !isMap {
		return "", false
	}
	action := strings.TrimSpace(strings.ToLower(strOr(m["action"], m["decision"])))
	msg := m["message"]
	if msg == nil {
		msg = m["reason"]
	}
	s, isStr := msg.(string)
	if (action == "continue" || action == "block") && isStr && strings.TrimSpace(s) != "" {
		return strings.TrimSpace(s), true
	}
	return "", false
}

func strOr(a, b any) string {
	if s, ok := a.(string); ok && s != "" {
		return s
	}
	if s, ok := b.(string); ok {
		return s
	}
	if a != nil {
		return fmt.Sprint(a)
	}
	if b != nil {
		return fmt.Sprint(b)
	}
	return ""
}

// FirstPreVerifyContinueMessage is get_pre_verify_continue_message over fixtures
// (first non-empty continue wins). No invoke_hook.
func FirstPreVerifyContinueMessage(results []any) (string, bool) {
	for _, r := range results {
		if msg, ok := ParsePreVerifyContinue(r); ok {
			return msg, true
		}
	}
	return "", false
}

// ParsePreVerifyShellShape is shell_hooks._parse_pre_verify.
func ParsePreVerifyShellShape(data map[string]any) map[string]string {
	if data == nil {
		return nil
	}
	msg, ok := ParsePreVerifyContinue(data)
	if !ok {
		return nil
	}
	return map[string]string{"action": "continue", "message": msg}
}
