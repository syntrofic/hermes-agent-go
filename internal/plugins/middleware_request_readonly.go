package plugins

import (
	"fmt"
)

// RequestMiddlewareResult mirrors hermes_cli.middleware.RequestMiddlewareResult.
type RequestMiddlewareResult struct {
	Payload         map[string]any
	OriginalPayload map[string]any
	Changed         bool
	Trace           []map[string]any
}

// SafeCopyMap is _safe_copy for dict payloads (shallow copy of top-level keys).
// Non-dict returns nil (callers only feed dict request/args through the chain).
func SafeCopyMap(payload any) map[string]any {
	m, ok := payload.(map[string]any)
	if !ok || m == nil {
		return nil
	}
	out := map[string]any{}
	for k, v := range m {
		out[k] = v
	}
	return out
}

// MiddlewareTraceEntry extracts source/reason/name from a middleware return dict,
// or {"source":"plugin"} when none are present (official _apply_request_chain).
func MiddlewareTraceEntry(result map[string]any) map[string]any {
	entry := map[string]any{}
	for _, key := range []string{"source", "reason", "name"} {
		if v, ok := result[key].(string); ok && v != "" {
			entry[key] = v
		}
	}
	if len(entry) == 0 {
		return map[string]any{"source": "plugin"}
	}
	return entry
}

// ApplyRequestChainOverResults feeds fixture middleware return values through
// _apply_request_chain logic (no invoke_middleware).
func ApplyRequestChainOverResults(payloadKey string, original, current map[string]any, results []any) RequestMiddlewareResult {
	trace := []map[string]any{}
	cur := SafeCopyMap(current)
	if cur == nil {
		cur = map[string]any{}
	}
	orig := SafeCopyMap(original)
	if orig == nil {
		orig = map[string]any{}
	}
	for _, r := range results {
		m, ok := r.(map[string]any)
		if !ok {
			continue
		}
		nextPayload, ok := m[payloadKey].(map[string]any)
		if !ok {
			continue
		}
		cur = SafeCopyMap(nextPayload)
		trace = append(trace, MiddlewareTraceEntry(m))
	}
	return RequestMiddlewareResult{
		Payload: cur, OriginalPayload: orig, Changed: len(trace) > 0, Trace: trace,
	}
}

// ApplyLLMRequestMiddlewareFixture mirrors apply_llm_request_middleware without invoke.
// When hasMiddleware is false, returns unchanged request. results are synthetic returns.
func ApplyLLMRequestMiddlewareFixture(request map[string]any, hasMiddleware bool, results []any) RequestMiddlewareResult {
	if !hasMiddleware {
		return RequestMiddlewareResult{Payload: request, OriginalPayload: request}
	}
	original := SafeCopyMap(request)
	current := SafeCopyMap(request)
	return ApplyRequestChainOverResults("request", original, current, results)
}

// ApplyToolRequestMiddlewareFixture mirrors apply_tool_request_middleware without
// live relay / invoke. relayRewrite non-nil simulates nemo_relay intercept rewrite.
func ApplyToolRequestMiddlewareFixture(
	args map[string]any,
	originalArgs map[string]any,
	relayRewrite map[string]any,
	hasMiddleware bool,
	results []any,
) RequestMiddlewareResult {
	if originalArgs == nil {
		originalArgs = args
	}
	original := SafeCopyMap(originalArgs)
	current := SafeCopyMap(args)
	trace := []map[string]any{}
	if relayRewrite != nil {
		// Compare by key/value identity of top-level map length + shared keys for fixture equality.
		if !mapsShallowEqual(relayRewrite, current) {
			current = SafeCopyMap(relayRewrite)
			trace = append(trace, map[string]any{"source": "nemo_relay"})
		}
	}
	if !hasMiddleware {
		payload := args
		if len(trace) > 0 {
			payload = current
		}
		return RequestMiddlewareResult{
			Payload: payload, OriginalPayload: args, Changed: len(trace) > 0, Trace: trace,
		}
	}
	chain := ApplyRequestChainOverResults("args", original, current, results)
	// Prepend relay trace entries
	if len(trace) > 0 {
		chain.Trace = append(trace, chain.Trace...)
		chain.Changed = true
	}
	return chain
}

// MiddlewareNextCallTwiceError is the RuntimeError typography for double next_call().
func MiddlewareNextCallTwiceError(kind, callbackName string) string {
	return fmt.Sprintf(
		"Middleware '%s' callback %s called next_call() more than once; downstream execution is single-use",
		kind, callbackName)
}

// MiddlewareFailureSurface is the surface= label passed to _report_hook_failure.
const MiddlewareFailureSurface = "Middleware"

func mapsShallowEqual(a, b map[string]any) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		bv, ok := b[k]
		if !ok || bv != v {
			return false
		}
	}
	return true
}
