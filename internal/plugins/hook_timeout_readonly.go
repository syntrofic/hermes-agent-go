package plugins

import (
	"fmt"
	"strconv"
)

// HookTimeoutSuppressionSeconds is official _HOOK_TIMEOUT_SUPPRESSION_SECONDS.
const HookTimeoutSuppressionSeconds = 60.0

// HookMaxAbandonedWorkers is official _HOOK_MAX_ABANDONED_WORKERS.
const HookMaxAbandonedWorkers = 3

// HookSuppressionKey is (hook_name, callback_id) — fixture string id, not Go pointer.
type HookSuppressionKey struct {
	HookName   string
	CallbackID string
}

// HookGateKey is (*suppression_key, call_identity).
type HookGateKey struct {
	HookSuppressionKey
	CallID string
}

// HookTimeoutState is a fixture snapshot of the timeout bookkeeping maps.
type HookTimeoutState struct {
	Running         map[HookGateKey]struct{}
	Abandoned       map[HookSuppressionKey]map[HookGateKey]struct{}
	SuppressedUntil map[HookSuppressionKey]float64 // monotonic deadline
}

// HookSkipReason classifies why a bounded hook callback would be skipped.
type HookSkipReason int

const (
	HookSkipNone HookSkipReason = iota
	HookSkipRunningOrSuppressed
	HookSkipAbandonedCap
)

// ShouldSkipHookCallback is the admission gate of _run_hook_callback_bounded
// over fixture state (no worker thread). now is a monotonic clock value.
func ShouldSkipHookCallback(st HookTimeoutState, gate HookGateKey, now float64) HookSkipReason {
	supp := gate.HookSuppressionKey
	if st.Running != nil {
		if _, ok := st.Running[gate]; ok {
			return HookSkipRunningOrSuppressed
		}
	}
	if st.SuppressedUntil != nil {
		if until, ok := st.SuppressedUntil[supp]; ok && until > now {
			return HookSkipRunningOrSuppressed
		}
	}
	if st.Abandoned != nil {
		if abandoned := st.Abandoned[supp]; len(abandoned) >= HookMaxAbandonedWorkers {
			return HookSkipAbandonedCap
		}
	}
	return HookSkipNone
}

// HookSkippedAfterTimeoutWarning is the skip typography for running/suppressed.
func HookSkippedAfterTimeoutWarning(hookName, callbackName string) string {
	return fmt.Sprintf(
		"Hook '%s' callback %s skipped after previous timeout or while still running",
		hookName, callbackName)
}

// HookAbandonedCapWarning is the skip typography at the abandoned-worker cap.
func HookAbandonedCapWarning(hookName, callbackName, module string, abandonedCount int) string {
	if module == "" {
		module = "unknown plugin"
	}
	return fmt.Sprintf(
		"Hook '%s' callback %s (%s) skipped: %d abandoned worker(s) still running — "+
			"the plugin is hung; fix or disable it (retried when a worker finishes)",
		hookName, callbackName, module, abandonedCount)
}

// HookTimedOutWarning is the timeout typography (%gs → FormatFloat 'g').
func HookTimedOutWarning(hookName, callbackName string, timeout float64) string {
	return fmt.Sprintf("Hook '%s' callback %s timed out after %ss — skipping",
		hookName, callbackName, strconv.FormatFloat(timeout, 'g', -1, 64))
}

// HookWorkerStartFailedWarning is the worker-start failure typography.
func HookWorkerStartFailedWarning(hookName, callbackName, errText string) string {
	return fmt.Sprintf("Hook '%s' callback %s worker failed to start: %s — skipping",
		hookName, callbackName, errText)
}

// RecordHookAbandoned adds gate to the abandoned set for suppression (fixture).
func RecordHookAbandoned(st *HookTimeoutState, gate HookGateKey) {
	if st.Abandoned == nil {
		st.Abandoned = map[HookSuppressionKey]map[HookGateKey]struct{}{}
	}
	supp := gate.HookSuppressionKey
	set := st.Abandoned[supp]
	if set == nil {
		set = map[HookGateKey]struct{}{}
		st.Abandoned[supp] = set
	}
	set[gate] = struct{}{}
}

// ReleaseHookGate removes a finished call from running/abandoned bookkeeping.
func ReleaseHookGate(st *HookTimeoutState, gate HookGateKey) {
	if st.Running != nil {
		delete(st.Running, gate)
	}
	if st.Abandoned == nil {
		return
	}
	supp := gate.HookSuppressionKey
	set := st.Abandoned[supp]
	if set == nil {
		return
	}
	delete(set, gate)
	if len(set) == 0 {
		delete(st.Abandoned, supp)
	}
}
