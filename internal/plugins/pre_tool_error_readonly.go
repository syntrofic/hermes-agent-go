package plugins

import (
	"fmt"
	"strings"
)

// FailoverReasonNames is the string value set of agent.error_classifier.FailoverReason.
var FailoverReasonNames = map[string]struct{}{
	"auth": {}, "auth_permanent": {}, "billing": {}, "rate_limit": {},
	"upstream_rate_limit": {}, "upstream_blocked": {}, "region_blocked": {},
	"overloaded": {}, "server_error": {}, "timeout": {}, "ssl_cert_verification": {},
	"context_overflow": {}, "payload_too_large": {}, "image_too_large": {}, "image_corrupt": {},
	"model_not_found": {}, "provider_policy_blocked": {}, "data_policy_denied": {},
	"content_policy_blocked": {}, "guardrail_blocked": {}, "model_entitlement": {},
	"incomplete_response": {}, "format_error": {}, "role_alternation": {},
	"invalid_encrypted_content": {}, "multimodal_tool_content_unsupported": {},
	"reasoning_mandatory": {}, "reasoning_configuration": {},
	"thinking_signature": {}, "long_context_tier": {}, "oauth_long_context_beta_forbidden": {},
	"llama_cpp_grammar_pattern": {}, "unknown": {},
}

// ParseFailoverReasonName accepts a string reason (case-insensitive strip) if known.
func ParseFailoverReasonName(reason any) (string, bool) {
	s, ok := reason.(string)
	if !ok {
		return "", false
	}
	s = strings.TrimSpace(strings.ToLower(s))
	if _, ok := FailoverReasonNames[s]; ok {
		return s, true
	}
	return "", false
}

// SanitizeApiErrorClassification picks the first valid reason from fixture results
// and copies hint flags / capped message / error_context. No invoke_hook.
func SanitizeApiErrorClassification(results []any) (winner map[string]any, skippedValid int) {
	type pair struct {
		result map[string]any
		reason string
	}
	var valid []pair
	for _, r := range results {
		m, ok := r.(map[string]any)
		if !ok {
			continue
		}
		reason, ok := ParseFailoverReasonName(m["reason"])
		if !ok {
			continue
		}
		valid = append(valid, pair{m, reason})
	}
	if len(valid) == 0 {
		return nil, 0
	}
	result, reason := valid[0].result, valid[0].reason
	out := map[string]any{"reason": reason}
	for _, key := range []string{"retryable", "should_compress", "should_rotate_credential", "should_fallback"} {
		if _, ok := result[key]; ok {
			out[key] = truthyBool(result[key])
		}
	}
	if msg, ok := result["message"].(string); ok && strings.TrimSpace(msg) != "" {
		m := strings.TrimSpace(msg)
		if len(m) > 500 {
			m = m[:500]
		}
		out["message"] = m
	}
	if ec, ok := result["error_context"].(map[string]any); ok {
		out["error_context"] = ec
	}
	return out, len(valid) - 1
}

func truthyBool(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case int:
		return x != 0
	case float64:
		return x != 0
	case string:
		return x != ""
	default:
		return v != nil
	}
}

// SkippedApiErrorClassificationsWarning is the run-all-then-pick-first warning.
func SkippedApiErrorClassificationsWarning(skipped int) string {
	return fmt.Sprintf(
		"transform_api_error_classification: skipped %d valid classification(s) after the "+
			"first result in registration order won (run-all-then-pick-first)", skipped)
}

// ParsePreToolCallShellShape is shell_hooks._parse_pre_tool_call (block/modify/approve).
func ParsePreToolCallShellShape(data map[string]any) map[string]any {
	if data == nil {
		return nil
	}
	dialects := []struct {
		verb, primary, secondary, payload string
	}{
		{"action", "message", "reason", "args"},
		{"decision", "reason", "message", "tool_input"},
	}
	for _, d := range dialects {
		if data[d.verb] == "block" {
			return map[string]any{
				"action":  "block",
				"message": ShellBlockMessage(data[d.primary], data[d.secondary]),
			}
		}
	}
	for _, d := range dialects {
		if data[d.verb] == "modify" {
			if payload, ok := data[d.payload].(map[string]any); ok {
				return map[string]any{"action": "modify", "args": payload}
			}
		}
	}
	if data["action"] == "approve" {
		out := map[string]any{"action": "approve"}
		for _, key := range []string{"message", "rule_key"} {
			if v, ok := data[key].(string); ok && strings.TrimSpace(v) != "" {
				out[key] = strings.TrimSpace(v)
			}
		}
		return out
	}
	return nil
}

// PreToolCallDirective is the resolved pre_tool_call outcome (fixture path).
type PreToolCallDirective struct {
	Action       string // "block", "approve", or ""
	Message      string
	RuleKey      string
	ModifiedArgs map[string]any
}

// ResolvePreToolCallDirective mirrors _get_pre_tool_call_directive_details over
// fixture results: modify merges accumulate; block > approve; block needs message.
// No invoke_hook / no whitelist thread state.
func ResolvePreToolCallDirective(results []any, originalArgs map[string]any) PreToolCallDirective {
	var modified map[string]any
	var firstApprove *PreToolCallDirective
	for _, r := range results {
		m, ok := r.(map[string]any)
		if !ok {
			continue
		}
		action, _ := m["action"].(string)
		if action == "modify" {
			partial, ok := m["args"].(map[string]any)
			if ok && len(partial) > 0 {
				base := modified
				if base == nil {
					base = map[string]any{}
					for k, v := range originalArgs {
						base[k] = v
					}
				}
				next := map[string]any{}
				for k, v := range base {
					next[k] = v
				}
				for k, v := range partial {
					next[k] = v
				}
				modified = next
			}
			continue
		}
		if action != "block" && action != "approve" {
			continue
		}
		msg, _ := m["message"].(string)
		if msg == "" {
			msg = ""
		} else if strings.TrimSpace(msg) == "" && action == "block" {
			continue
		}
		if action == "block" {
			if msg == "" {
				continue
			}
			return PreToolCallDirective{Action: "block", Message: msg, ModifiedArgs: modified}
		}
		if firstApprove == nil {
			ruleKey := ""
			if rk, ok := m["rule_key"].(string); ok {
				ruleKey = strings.TrimSpace(rk)
			}
			firstApprove = &PreToolCallDirective{
				Action: "approve", Message: nonemptyOrEmpty(msg), RuleKey: ruleKey, ModifiedArgs: modified,
			}
		}
	}
	if firstApprove != nil {
		firstApprove.ModifiedArgs = modified
		return *firstApprove
	}
	return PreToolCallDirective{ModifiedArgs: modified}
}

func nonemptyOrEmpty(msg string) string {
	if strings.TrimSpace(msg) == "" {
		return ""
	}
	return msg
}

// ToolWhitelistDeniedMessage is the thread-whitelist block fmt default shape.
func ToolWhitelistDeniedMessage(toolName string) string {
	return fmt.Sprintf("Tool '%s' denied", toolName)
}
