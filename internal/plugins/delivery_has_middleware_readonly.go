package plugins

// CallbackBag is a fixture stand-in for registered hook/middleware callback lists.
// Values are opaque ids (TESTONLY-…); presence/length matter, not callability.
type CallbackBag map[string][]string

// HasMiddleware reports official has_middleware over a fixture bag + safeWorker.
// Unknown/empty kind → false. No discovery / no manager.
func HasMiddleware(bag CallbackBag, kind string, safeWorker bool) bool {
	if safeWorker {
		return false
	}
	return len(bag[kind]) > 0
}

// HasHook reports official has_hook over a fixture bag + safeWorker.
func HasHook(bag CallbackBag, hookName string, safeWorker bool) bool {
	if safeWorker {
		return false
	}
	return len(bag[hookName]) > 0
}

// MiddlewareCallbackCount is len(_middleware[kind]) for empty-chain checks.
func MiddlewareCallbackCount(bag CallbackBag, kind string) int {
	return len(bag[kind])
}

// ShouldShortCircuitRequestMiddleware is apply_*_request_middleware's has_middleware gate.
func ShouldShortCircuitRequestMiddleware(bag CallbackBag, kind string, safeWorker bool) bool {
	return !HasMiddleware(bag, kind, safeWorker)
}

// ComposeMiddlewareInvokeResults mirrors invoke_middleware result collection over
// fixture returns (no callback invoke). When payloadKey is set, dict returns under
// that key update the composed payload for subsequent logical steps.
type MiddlewareComposeResult struct {
	Results         []any
	ComposedPayload map[string]any // final payload under payloadKey (nil if unused)
}

// ComposeMiddlewareInvokeResults filters non-nil fixture returns; optional payloadKey composition.
func ComposeMiddlewareInvokeResults(payloadKey string, initialPayload map[string]any, returns []any) MiddlewareComposeResult {
	out := MiddlewareComposeResult{}
	if payloadKey != "" {
		out.ComposedPayload = SafeCopyMap(initialPayload)
	}
	for _, ret := range returns {
		if ret == nil {
			continue
		}
		out.Results = append(out.Results, ret)
		if payloadKey == "" {
			continue
		}
		m, ok := ret.(map[string]any)
		if !ok {
			continue
		}
		next, ok := m[payloadKey].(map[string]any)
		if ok {
			out.ComposedPayload = SafeCopyMap(next)
		}
	}
	return out
}

// SafeWorkerMiddlewareInvokeReturnsEmpty documents safe_worker → [] from invoke_middleware.
func SafeWorkerMiddlewareInvokeReturnsEmpty(safeWorker bool) bool {
	return safeWorker
}

// DispatchEventPlan is the admission result of _dispatch_event without queue/worker.
type DispatchEventPlan struct {
	Scheduled       int
	Dropped         bool
	DropWarning     string
	NoSubscribers   bool
	WouldEnqueue    bool
	PendingAfter    int
}

// PlanDispatchEvent mirrors _dispatch_event gates over fixtures (no queue put).
// queueFull simulates put_nowait raising Full after budget check passed.
func PlanDispatchEvent(
	event string,
	subscriberCount int,
	depth, pending int,
	queueFull bool,
) DispatchEventPlan {
	if ShouldDropEventForDepth(depth) {
		return DispatchEventPlan{
			Dropped: true, DropWarning: EventRecursionCapWarning(event),
		}
	}
	if subscriberCount == 0 {
		return DispatchEventPlan{NoSubscribers: true}
	}
	if ShouldDropEventForPending(pending) {
		return DispatchEventPlan{
			Dropped: true, DropWarning: EventPendingBudgetWarning(event), PendingAfter: pending,
		}
	}
	if queueFull {
		return DispatchEventPlan{
			Dropped: true, DropWarning: EventPendingBudgetWarning(event), PendingAfter: pending,
		}
	}
	return DispatchEventPlan{
		Scheduled: subscriberCount, WouldEnqueue: true, PendingAfter: pending + 1,
	}
}

// SubscriberStillActive is the unload re-check in _deliver_event (identity by CallbackID).
func SubscriberStillActive(subs map[string][]EventSubscription, event, owner, callbackID string) bool {
	for _, s := range subs[event] {
		if s.Owner == owner && s.CallbackID == callbackID {
			return true
		}
	}
	return false
}

// CountSubscribers returns subscription count for an event.
func CountSubscribers(subs map[string][]EventSubscription, event string) int {
	return len(subs[event])
}

// EventDeliveryGenerationMismatch is true when queued generation != current (drop silently).
func EventDeliveryGenerationMismatch(itemGeneration, currentGeneration int) bool {
	return itemGeneration != currentGeneration
}

// MarkEventPendingDelta applies +1/-1 to a fixture pending-by-generation map.
func MarkEventPendingDelta(pendingByGen map[int]int, generation, delta int) map[int]int {
	if pendingByGen == nil {
		pendingByGen = map[int]int{}
	}
	next := pendingByGen[generation] + delta
	if next < 0 {
		next = 0
	}
	if next == 0 {
		delete(pendingByGen, generation)
	} else {
		pendingByGen[generation] = next
	}
	return pendingByGen
}
