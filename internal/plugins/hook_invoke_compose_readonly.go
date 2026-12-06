package plugins

// HookCallbackOutcomeKind classifies one fixture callback result for
// _run_hook_callbacks without invoking live callables.
type HookCallbackOutcomeKind int

const (
	HookOutcomeValue HookCallbackOutcomeKind = iota
	HookOutcomeNil
	HookOutcomeSkipped // official _HOOK_SKIPPED
	HookOutcomeRaised
)

// HookCallbackOutcome is one fixture callback step.
type HookCallbackOutcome struct {
	Kind       HookCallbackOutcomeKind
	Value      any
	CallbackID string
	ExcType    string
	ExcText    string
}

// HookInvokeComposeResult is the collected non-nil results + failed ids.
type HookInvokeComposeResult struct {
	Results   []any
	FailedIDs []string
}

// ComposeHookCallbackOutcomes mirrors _run_hook_callbacks result collection over
// fixture outcomes: skip/raise mark failed; fail-closed hooks append block
// directives; nil values are dropped. No spawn / no invoke / no report I/O.
func ComposeHookCallbackOutcomes(hookName string, outcomes []HookCallbackOutcome) HookInvokeComposeResult {
	out := HookInvokeComposeResult{}
	failClosed := IsFailClosedHook(hookName)
	for _, o := range outcomes {
		switch o.Kind {
		case HookOutcomeSkipped:
			out.FailedIDs = append(out.FailedIDs, o.CallbackID)
			if failClosed {
				d, _ := FailClosedBlockOnSkip(hookName)
				out.Results = append(out.Results, d.AsMap())
			}
		case HookOutcomeRaised:
			out.FailedIDs = append(out.FailedIDs, o.CallbackID)
			if failClosed {
				d, _ := FailClosedBlockOnRaise(hookName, o.CallbackID, o.ExcType, o.ExcText)
				out.Results = append(out.Results, d.AsMap())
			}
		case HookOutcomeNil:
			// drop
		case HookOutcomeValue:
			if o.Value != nil {
				out.Results = append(out.Results, o.Value)
			}
		}
	}
	return out
}

// SafeWorkerInvokeHookReturnsEmpty documents safe_worker → [] from invoke_hook.
func SafeWorkerInvokeHookReturnsEmpty(safeWorker bool) bool {
	return safeWorker
}

// IterHookCallbackIDs is iter_hook_callbacks over a CallbackBag (fixture ids).
// safeWorker → empty snapshot. Does not return live callables.
func IterHookCallbackIDs(bag CallbackBag, hookName string, safeWorker bool) []string {
	if safeWorker {
		return nil
	}
	ids := bag[hookName]
	if len(ids) == 0 {
		return nil
	}
	out := make([]string, len(ids))
	copy(out, ids)
	return out
}

// PlanInvokeHook applies EnsureTelemetrySchemaVersion then ComposeHookCallbackOutcomes
// when safeWorker is false; otherwise returns empty results (no mutate of kwargs).
func PlanInvokeHook(
	hookName string,
	safeWorker bool,
	kwargs map[string]any,
	outcomes []HookCallbackOutcome,
) (kwargsOut map[string]any, results HookInvokeComposeResult) {
	if SafeWorkerInvokeHookReturnsEmpty(safeWorker) {
		return kwargs, HookInvokeComposeResult{}
	}
	kwargsOut = EnsureTelemetrySchemaVersion(hookName, kwargs)
	results = ComposeHookCallbackOutcomes(hookName, outcomes)
	return kwargsOut, results
}
