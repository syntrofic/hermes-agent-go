package plugins

import (
	"fmt"
)

// ObserverSchemaVersion is official hermes_cli.middleware.OBSERVER_SCHEMA_VERSION.
const ObserverSchemaVersion = "hermes.observer.v1"

// PluginCommandAwaitTimeoutSecs is official _PLUGIN_COMMAND_AWAIT_TIMEOUT_SECS.
const PluginCommandAwaitTimeoutSecs = 30.0

// HookParamKind mirrors inspect.Parameter kinds we care about for narrowing.
type HookParamKind int

const (
	HookParamPositionalOrKeyword HookParamKind = iota
	HookParamKeywordOnly
	HookParamVarKeyword
	HookParamOther // POSITIONAL_ONLY / VAR_POSITIONAL — not accepted as kwargs keys
)

// HookParamSpec is a fixture description of a callback signature (no live callable).
type HookParamSpec struct {
	Name string
	Kind HookParamKind
}

// HookCallbackKwargs is official _hook_callback_kwargs over a fixture signature.
// introspectable=false → full payload copy (TypeError/ValueError path).
func HookCallbackKwargs(params []HookParamSpec, introspectable bool, payload map[string]any) map[string]any {
	out := map[string]any{}
	if !introspectable {
		for k, v := range payload {
			out[k] = v
		}
		return out
	}
	for _, p := range params {
		if p.Kind == HookParamVarKeyword {
			for k, v := range payload {
				out[k] = v
			}
			return out
		}
	}
	accepted := map[string]struct{}{}
	for _, p := range params {
		if p.Kind == HookParamPositionalOrKeyword || p.Kind == HookParamKeywordOnly {
			accepted[p.Name] = struct{}{}
		}
	}
	for k, v := range payload {
		if _, ok := accepted[k]; ok {
			out[k] = v
		}
	}
	return out
}

// EnsureTelemetrySchemaVersion is invoke_hook's setdefault for non-gateway_platform_event.
// Returns a shallow copy with telemetry_schema_version filled when missing.
func EnsureTelemetrySchemaVersion(hookName string, kwargs map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range kwargs {
		out[k] = v
	}
	if hookName == "gateway_platform_event" {
		return out
	}
	if _, ok := out["telemetry_schema_version"]; !ok {
		out["telemetry_schema_version"] = ObserverSchemaVersion
	}
	return out
}

// PluginCommandAwaitTimeoutError is the TimeoutError typography for hung async handlers.
func PluginCommandAwaitTimeoutError() string {
	return fmt.Sprintf("Plugin command async handler did not complete within %.0fs",
		PluginCommandAwaitTimeoutSecs)
}

// EventSubscription is an owner-tagged fixture subscription row.
type EventSubscription struct {
	Owner string
	// CallbackID is a fixture id (no live callable).
	CallbackID string
}

// EventSubscriberMustBeCallable is the TypeError typography for non-callable subscribe.
func EventSubscriberMustBeCallable() string {
	return "Event subscriber callback must be callable"
}

// AppendEventSubscription appends an owner-tagged subscription (fixture map).
func AppendEventSubscription(
	subs map[string][]EventSubscription,
	event, owner, callbackID string,
) map[string][]EventSubscription {
	if subs == nil {
		subs = map[string][]EventSubscription{}
	}
	subs[event] = append(subs[event], EventSubscription{Owner: owner, CallbackID: callbackID})
	return subs
}

// RemovePluginSubscriptions is official _remove_plugin_subscriptions over a fixture map.
// Returns the new map and removed count.
func RemovePluginSubscriptions(
	subs map[string][]EventSubscription,
	owner string,
) (map[string][]EventSubscription, int) {
	if subs == nil {
		return nil, 0
	}
	removed := 0
	out := map[string][]EventSubscription{}
	for event, entries := range subs {
		var retained []EventSubscription
		for _, e := range entries {
			if e.Owner == owner {
				removed++
				continue
			}
			retained = append(retained, e)
		}
		if len(retained) > 0 {
			out[event] = retained
		}
	}
	return out, removed
}

// QualifyPluginEvent is emit's forced namespace: pluginKey:bareEvent.
func QualifyPluginEvent(pluginKey, bareEvent string) string {
	return pluginKey + ":" + bareEvent
}
