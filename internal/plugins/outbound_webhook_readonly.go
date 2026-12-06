package plugins

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

// Outbound webhook constants (agent.outbound_webhooks; no HTTP send).
const (
	DefaultOutboundTimeoutSeconds = 10
	MaxOutboundTimeoutSeconds     = 60
	OutboundUserAgent             = "Hermes-Agent-Outbound-Webhook"
	OutboundMatcherKind           = "outbound webhook"
)

// OutboundWebhookTarget is the fixture-facing parse result for hooks.outbound[].
// Secret value stays unexported; assert only HasSecret / signature header present.
type OutboundWebhookTarget struct {
	URL        string
	Events     []string
	Name       string
	Matcher    string
	HasMatcher bool
	Timeout    int
	HasSecret  bool
	secret     string
}

// Label is WebhookTarget.label (name or url).
func (t OutboundWebhookTarget) Label() string {
	if strings.TrimSpace(t.Name) != "" {
		return t.Name
	}
	return t.URL
}

// SignatureHeader256 is X-Hermes-Signature-256 when a secret is present; else "".
func (t OutboundWebhookTarget) SignatureHeader256(body []byte) string {
	if !t.HasSecret || t.secret == "" {
		return ""
	}
	return OutboundHMACSignatureHeader(t.secret, body)
}

// OutboundHMACSignatureHeader formats sha256=<hex> over body (fixture secret only).
func OutboundHMACSignatureHeader(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// OutboundSecretOpts supplies fixture secret resolution (no live environ).
// Prefer SecretEnv key lookup in Env; else inline Secret if non-empty.
// Never log Env values.
type OutboundSecretOpts struct {
	Env map[string]string // fixture environ; values may be TESTONLY-…
}

// ParseOutboundWebhookTarget is outbound_webhooks._parse_single_target (no send / no live env).
func ParseOutboundWebhookTarget(index int, raw any, opts OutboundSecretOpts) (target *OutboundWebhookTarget, warns []string) {
	prefix := fmt.Sprintf("hooks.outbound[%d]", index)
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, []string{fmt.Sprintf("%s must be a mapping with 'url' and 'events' keys; got %s", prefix, typeName(raw))}
	}
	url, _ := m["url"].(string)
	if strings.TrimSpace(url) == "" {
		return nil, []string{fmt.Sprintf("%s is missing a non-empty 'url'", prefix)}
	}
	url = strings.TrimSpace(url)
	lower := strings.ToLower(url)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		return nil, []string{fmt.Sprintf("%s.url must be http(s); got %s — skipped", prefix, pyQuote(url))}
	}
	if strings.HasPrefix(lower, "http://") {
		warns = append(warns, fmt.Sprintf(
			"%s.url uses plain http:// — payloads (including tool inputs) travel unencrypted. Prefer https.", prefix))
	}
	validList := strings.Join(sortedValidHooks(), ", ")
	eventsRaw, ok := asList(m["events"])
	if !ok || len(eventsRaw) == 0 {
		return nil, append(warns, fmt.Sprintf("%s needs a non-empty 'events' list (valid: %s)", prefix, validList))
	}
	var events []string
	for _, ev := range eventsRaw {
		s, ok := ev.(string)
		if !ok {
			warns = append(warns, fmt.Sprintf("%s: unknown event %s ignored (valid: %s)", prefix, pyReprAny(ev), validList))
			continue
		}
		if !IsValidHookName(s) {
			warns = append(warns, fmt.Sprintf("%s: unknown event %s ignored (valid: %s)", prefix, pyQuote(s), validList))
			continue
		}
		events = append(events, s)
	}
	if len(events) == 0 {
		return nil, append(warns, fmt.Sprintf("%s has no valid events — skipped", prefix))
	}
	var matcher any
	if v, exists := m["matcher"]; exists {
		matcher = v
	}
	hasMatcher := false
	matcherStr := ""
	if matcher != nil {
		if s, ok := matcher.(string); ok {
			matcherStr = s
			hasMatcher = true
		} else {
			warns = append(warns, fmt.Sprintf("%s.matcher must be a string regex; ignoring", prefix))
		}
	}
	if hasMatcher {
		toolScoped := false
		for _, e := range events {
			if _, ok := ShellToolEvents[e]; ok {
				toolScoped = true
				break
			}
		}
		if !toolScoped {
			warns = append(warns, fmt.Sprintf(
				"%s.matcher=%s will be ignored — matcher is only honored for pre_tool_call / post_tool_call.",
				prefix, pyQuote(matcherStr)))
			hasMatcher = false
			matcherStr = ""
		}
	}
	timeout := DefaultOutboundTimeoutSeconds
	timeoutRaw, hasTimeout := m["timeout"]
	if hasTimeout {
		t, err := toInt(timeoutRaw)
		if err != nil {
			warns = append(warns, fmt.Sprintf(
				"%s.timeout must be an int (got %s); using default %ds",
				prefix, pyReprAny(timeoutRaw), DefaultOutboundTimeoutSeconds))
			timeout = DefaultOutboundTimeoutSeconds
		} else {
			timeout = t
		}
	}
	if timeout < 1 {
		timeout = 1
	}
	if timeout > MaxOutboundTimeoutSeconds {
		timeout = MaxOutboundTimeoutSeconds
	}
	name := ""
	if s, ok := m["name"].(string); ok {
		name = strings.TrimSpace(s)
	}
	secret := ""
	hasSecret := false
	if secretEnv, ok := m["secret_env"].(string); ok && strings.TrimSpace(secretEnv) != "" {
		key := strings.TrimSpace(secretEnv)
		val := ""
		if opts.Env != nil {
			val = opts.Env[key]
		}
		if val != "" {
			secret = val
			hasSecret = true
		} else {
			warns = append(warns, fmt.Sprintf(
				"%s.secret_env=%s is not set in the environment — deliveries will be UNSIGNED",
				prefix, pyQuote(key)))
		}
	} else if s, ok := m["secret"].(string); ok && s != "" {
		secret = s
		hasSecret = true
	}
	// Normalize matcher strip like mixin __post_init__
	if hasMatcher {
		matcherStr = strings.TrimSpace(matcherStr)
		if matcherStr == "" {
			hasMatcher = false
		}
	}
	return &OutboundWebhookTarget{
		URL: url, Events: events, Name: name,
		Matcher: matcherStr, HasMatcher: hasMatcher, Timeout: timeout,
		HasSecret: hasSecret, secret: secret,
	}, warns
}

// ParseOutboundWebhookTargets parses hooks.outbound list (iter_configured_targets shape).
func ParseOutboundWebhookTargets(outbound any, opts OutboundSecretOpts) (targets []OutboundWebhookTarget, warns []string) {
	list, ok := asList(outbound)
	if !ok || outbound == nil {
		return nil, nil
	}
	for i, raw := range list {
		t, w := ParseOutboundWebhookTarget(i, raw, opts)
		warns = append(warns, w...)
		if t != nil {
			targets = append(targets, *t)
		}
	}
	return targets, warns
}

// OutboundRegistrationKey is (home, event, url) for idempotent wiring fixtures.
func OutboundRegistrationKey(homeKey, event, url string) [3]string {
	return [3]string{homeKey, event, url}
}

// SerializeOutboundWebhookPayload is outbound_webhooks._serialize_payload over fixtures.
// profile/cwd/kanban come from ShellPayloadOpts; deliveryID/timestamp are caller fixtures.
func SerializeOutboundWebhookPayload(event string, kwargs map[string]any, opts ShellPayloadOpts, deliveryID, timestamp string) ([]byte, error) {
	fields := ShellPayloadFields(kwargs, opts)
	payload := map[string]any{
		"hook_event_name": event,
		"profile":         opts.Profile,
		"delivery_id":     deliveryID,
		"timestamp":       timestamp,
	}
	// Official spreads _payload_fields which already includes profile/cwd/...; last profile from opts wins via explicit set above.
	for k, v := range fields {
		if k == "profile" {
			continue // keep fire-time profile from opts (same value)
		}
		payload[k] = v
	}
	payload["profile"] = opts.Profile
	return json.Marshal(payload)
}

// BuildOutboundDeliveryHeaders is the headers map from _build_delivery (no HTTP).
func BuildOutboundDeliveryHeaders(event, deliveryID string, target OutboundWebhookTarget, body []byte) map[string]string {
	headers := map[string]string{
		"Content-Type":     "application/json",
		"User-Agent":       OutboundUserAgent,
		"X-Hermes-Event":   event,
		"X-Hermes-Delivery": deliveryID,
	}
	if sig := target.SignatureHeader256(body); sig != "" {
		headers["X-Hermes-Signature-256"] = sig
	}
	return headers
}

// OutboundTargetShouldFire reports whether a tool-scoped event passes the matcher.
func OutboundTargetShouldFire(event string, target OutboundWebhookTarget, toolName *string) bool {
	if _, scoped := ShellToolEvents[event]; !scoped {
		return true
	}
	if !target.HasMatcher {
		return MatchesTool("", nil, toolName)
	}
	re, norm, _ := CompileToolMatcher(OutboundMatcherKind, target.Matcher)
	return MatchesTool(norm, re, toolName)
}
