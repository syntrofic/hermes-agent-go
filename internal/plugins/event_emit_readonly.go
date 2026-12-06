package plugins

import (
	"fmt"
)

// HermesEventNamespace is official HERMES_EVENT_NAMESPACE.
const HermesEventNamespace = "hermes"

// EventEmitDepthCap is official _EVENT_EMIT_DEPTH_CAP.
const EventEmitDepthCap = 8

// EventPendingCap is official _EVENT_PENDING_CAP.
const EventPendingCap = 64

// EventRecursionCapWarning is the depth-cap drop typography.
func EventRecursionCapWarning(event string) string {
	return fmt.Sprintf(
		"Event bus recursion cap (%d) exceeded while dispatching '%s' — dropping this emit to prevent an infinite loop",
		EventEmitDepthCap, event)
}

// EventPendingBudgetWarning is the pending-budget drop typography.
func EventPendingBudgetWarning(event string) string {
	return fmt.Sprintf(
		"Event bus pending budget (%d) exhausted while dispatching '%s' — dropping this emit",
		EventPendingCap, event)
}

// ShouldDropEventForDepth is the depth gate of _dispatch_event (no queue).
func ShouldDropEventForDepth(depth int) bool {
	return depth >= EventEmitDepthCap
}

// ShouldDropEventForPending is the pending-budget gate (no queue).
func ShouldDropEventForPending(pending int) bool {
	return pending >= EventPendingCap
}

// ValidateEmitEventName is emit() admission: invalid / namespaced refuse.
// Returns (qualifiedEvent, warning, errorText). On success warning and error
// are empty and qualified is pluginKey:event. Does not dispatch.
func ValidateEmitEventName(pluginKey string, event any) (qualified, warning, errText string) {
	s, ok := event.(string)
	if !ok || s == "" {
		warning = fmt.Sprintf("Plugin '%s' tried to emit an invalid event name %s",
			pluginKey, auxKeyRepr(event))
		errText = fmt.Sprintf("Plugin '%s' emit() requires a non-empty event name", pluginKey)
		return "", warning, errText
	}
	if containsColon(s) {
		warning = fmt.Sprintf(
			"Plugin '%s' tried to emit namespaced/reserved event '%s' — a plugin may only emit "+
				"bare event names under its own '%s:' namespace (the '%s:' prefix is reserved "+
				"for core, and foreign namespaces are forbidden)",
			pluginKey, s, pluginKey, HermesEventNamespace)
		errText = fmt.Sprintf(
			"Plugin '%s' may not emit '%s': emit only the bare event name; "+
				"the namespace is forced to '%s:' and the '%s:' prefix is reserved for core",
			pluginKey, s, pluginKey, HermesEventNamespace)
		return "", warning, errText
	}
	return pluginKey + ":" + s, "", ""
}

func containsColon(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == ':' {
			return true
		}
	}
	return false
}

// EmitPayloadTypeError is the TypeError typography for a non-dict payload.
func EmitPayloadTypeError(pluginKey string) string {
	return fmt.Sprintf("Plugin '%s' emit() payload must be a dict or None", pluginKey)
}

// SubscribeRequiresEventError is subscribe() empty-name ValueError typography.
func SubscribeRequiresEventError(pluginName string) string {
	return fmt.Sprintf("Plugin '%s' subscribe() requires a non-empty event name", pluginName)
}
