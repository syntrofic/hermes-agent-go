package plugins

import (
	"fmt"
)

// Outbound queue / retry constants (agent.outbound_webhooks; no worker / no HTTP).
const (
	OutboundQueueMaxSize       = 256
	OutboundMaxDeliveryAttempts = 2
	OutboundRetryBackoffSeconds = 1.0
	OutboundFlushTimeoutSeconds = 5.0
)

// OutboundRegistrationKeySet is the (home, event, url) idempotence set.
type OutboundRegistrationKeySet map[[3]string]struct{}

// OutboundWireAction is one event→target wiring decision.
type OutboundWireAction struct {
	Key    [3]string
	Event  string
	Target OutboundWebhookTarget
	Info   string // register info log when newly wired
}

// PlanOutboundRegisterResult is register_from_config selection without manager/HTTP.
type PlanOutboundRegisterResult struct {
	Skip          RegistrationSkipReason
	SkipMsg       string
	Warns         []string
	Targets       []OutboundWebhookTarget // configured parse results
	NewlyWired    []OutboundWireAction    // keys not already registered
	WiredTargets  []OutboundWebhookTarget // targets with at least one new wire
	KeysAfter     OutboundRegistrationKeySet
}

// PlanOutboundRegister mirrors outbound register_from_config key selection (no wire / no send).
func PlanOutboundRegister(
	cfg any,
	safeWorker, hermesSafeMode bool,
	homeKey string,
	already OutboundRegistrationKeySet,
	secretOpts OutboundSecretOpts,
) PlanOutboundRegisterResult {
	targets, skip, skipMsg, warns := DecideOutboundRegistration(cfg, safeWorker, hermesSafeMode, secretOpts)
	out := PlanOutboundRegisterResult{
		Skip: skip, SkipMsg: skipMsg, Warns: warns, Targets: targets,
		KeysAfter: cloneOutboundKeys(already),
	}
	if skip != SkipNone {
		return out
	}
	if already == nil {
		already = OutboundRegistrationKeySet{}
	}
	keysAfter := cloneOutboundKeys(already)
	wiredTargetSeen := map[string]struct{}{}
	for _, target := range targets {
		wiredAny := false
		for _, event := range target.Events {
			key := OutboundRegistrationKey(homeKey, event, target.URL)
			if _, ok := keysAfter[key]; ok {
				continue
			}
			keysAfter[key] = struct{}{}
			action := OutboundWireAction{
				Key: key, Event: event, Target: target,
				Info: OutboundWebhookRegisteredInfo(event, target),
			}
			out.NewlyWired = append(out.NewlyWired, action)
			wiredAny = true
		}
		if wiredAny {
			if _, seen := wiredTargetSeen[target.URL+"\x00"+target.Label()]; !seen {
				wiredTargetSeen[target.URL+"\x00"+target.Label()] = struct{}{}
				out.WiredTargets = append(out.WiredTargets, target)
			}
		}
	}
	out.KeysAfter = keysAfter
	return out
}

// ForgetOutboundHomeKeys drops idempotence keys for home (re_register_config_hooks shape).
func ForgetOutboundHomeKeys(homeKey string, registered OutboundRegistrationKeySet) OutboundRegistrationKeySet {
	out := OutboundRegistrationKeySet{}
	for k := range registered {
		if k[0] == homeKey {
			continue
		}
		out[k] = struct{}{}
	}
	return out
}

// SelectOutboundEventsToWire lists events for a target not yet in registered.
func SelectOutboundEventsToWire(homeKey string, target OutboundWebhookTarget, registered OutboundRegistrationKeySet) []string {
	var out []string
	for _, event := range target.Events {
		key := OutboundRegistrationKey(homeKey, event, target.URL)
		if _, ok := registered[key]; ok {
			continue
		}
		out = append(out, event)
	}
	return out
}

// OutboundDeliveryRecord is the _build_delivery dict shape (fixture; no enqueue).
type OutboundDeliveryRecord struct {
	URL     string
	Label   string
	Event   string
	Body    []byte
	Headers map[string]string
	Timeout int
}

// BuildOutboundDeliveryRecord builds a delivery record from fixtures (no HTTP / no queue).
func BuildOutboundDeliveryRecord(event string, target OutboundWebhookTarget, body []byte, deliveryID string) OutboundDeliveryRecord {
	return OutboundDeliveryRecord{
		URL: target.URL, Label: target.Label(), Event: event,
		Body: body, Headers: BuildOutboundDeliveryHeaders(event, deliveryID, target, body),
		Timeout: target.Timeout,
	}
}

// OutboundQueueFullWarning is _enqueue Full log typography.
func OutboundQueueFullWarning(event, label string) string {
	return fmt.Sprintf(
		"outbound webhook queue full (%d pending) — dropping %s event for %s",
		OutboundQueueMaxSize, event, label)
}

// OutboundDeliveryCrashedWarning is worker-loop defensive crash log.
func OutboundDeliveryCrashedWarning(label string) string {
	if label == "" {
		label = "?"
	}
	return fmt.Sprintf("outbound webhook delivery crashed (target=%s)", label)
}

// OutboundRedirectWarning is deliver 3xx final warning (location is fixture-only).
func OutboundRedirectWarning(event, label, httpStatus, location string) string {
	if location == "" {
		location = "?"
	}
	return fmt.Sprintf(
		"outbound webhook target redirected (event=%s target=%s): %s -> %s — redirects are not "+
			"followed; update the configured url", event, label, httpStatus, location)
}

// OutboundRejectedWarning is deliver 4xx final warning.
func OutboundRejectedWarning(event, label, httpStatus string) string {
	return fmt.Sprintf(
		"outbound webhook rejected (event=%s target=%s): %s — not retrying", event, label, httpStatus)
}

// OutboundDeliveryFailedWarning is exhausted-attempts warning.
func OutboundDeliveryFailedWarning(attempts int, event, label, lastError string) string {
	return fmt.Sprintf(
		"outbound webhook delivery failed after %d attempt(s) (event=%s target=%s): %s",
		attempts, event, label, lastError)
}

// ClassifyOutboundHTTPStatus maps status to deliver branch (no HTTP).
// Returns "success" | "redirect" | "reject" | "retryable".
func ClassifyOutboundHTTPStatus(status int) string {
	if status >= 200 && status < 300 {
		return "success"
	}
	if status >= 300 && status < 400 {
		return "redirect"
	}
	if status >= 400 && status < 500 {
		return "reject"
	}
	return "retryable"
}

// ShouldRetryOutboundAttempt is the attempt loop gate (fixture).
func ShouldRetryOutboundAttempt(attempt, maxAttempts int, class string) bool {
	if class == "success" || class == "redirect" || class == "reject" {
		return false
	}
	return attempt < maxAttempts
}

func cloneOutboundKeys(in OutboundRegistrationKeySet) OutboundRegistrationKeySet {
	out := OutboundRegistrationKeySet{}
	for k := range in {
		out[k] = struct{}{}
	}
	return out
}
