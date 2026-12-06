package plugins

// MarkHookRunning adds gate to the running set (fixture; no worker).
func MarkHookRunning(st *HookTimeoutState, gate HookGateKey) {
	if st.Running == nil {
		st.Running = map[HookGateKey]struct{}{}
	}
	st.Running[gate] = struct{}{}
}

// OnHookTimeout records abandon + suppression after a timed-out callback (fixture).
func OnHookTimeout(st *HookTimeoutState, gate HookGateKey, now float64) {
	RecordHookAbandoned(st, gate)
	SetHookSuppressedUntil(st, gate.HookSuppressionKey, SuppressionDeadlineAfterTimeout(now))
	// Timed-out worker is no longer "running" in the admission sense for this gate id,
	// but abandoned tracks it; clear running so a new call id can be considered.
	if st.Running != nil {
		delete(st.Running, gate)
	}
}

// ClearExpiredSuppressions drops suppression entries with until <= now.
func ClearExpiredSuppressions(st *HookTimeoutState, now float64) int {
	if st.SuppressedUntil == nil {
		return 0
	}
	n := 0
	for k, until := range st.SuppressedUntil {
		if until <= now {
			delete(st.SuppressedUntil, k)
			n++
		}
	}
	return n
}

// AbandonedCount returns abandoned worker count for a suppression key.
func AbandonedCount(st HookTimeoutState, supp HookSuppressionKey) int {
	if st.Abandoned == nil {
		return 0
	}
	return len(st.Abandoned[supp])
}

// SelectSkipWarning returns the official skip warning for a skip reason (empty if none).
func SelectSkipWarning(reason HookSkipReason, hookName, callbackName, module string, abandonedCount int) string {
	switch reason {
	case HookSkipRunningOrSuppressed:
		return HookSkippedAfterTimeoutWarning(hookName, callbackName)
	case HookSkipAbandonedCap:
		return HookAbandonedCapWarning(hookName, callbackName, module, abandonedCount)
	default:
		return ""
	}
}
