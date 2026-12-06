package plugins

import (
	"fmt"
	"sort"
)

// ExecutionPayloadKey picks "request" vs "args" as in _run_execution_chain.
func ExecutionPayloadKey(kwargs map[string]any) string {
	if _, ok := kwargs["request"]; ok {
		return "request"
	}
	return "args"
}

// ExecutionFrameState is one middleware frame's next_call bookkeeping (no live callback).
type ExecutionFrameState struct {
	NextCalled     bool
	NextSucceeded  bool
	NextResult     any
	DownstreamErr  string // non-empty if downstream raised (original message)
}

// NextCallAttempt is the result of a single-use next_call attempt.
type NextCallAttempt struct {
	OK              bool
	Result          any
	TwiceError      string // set when next_call invoked twice
	DownstreamError string // set when downstream raised (wrapped as _DownstreamExecutionError)
}

// TryNextCall mirrors next_call() inside _run_execution_chain (fixture; no invoke).
// downstream returns (result, errText); errText non-empty means downstream failed.
func TryNextCall(frame *ExecutionFrameState, kind, callbackName string, downstream func() (any, string)) NextCallAttempt {
	if frame.NextCalled {
		return NextCallAttempt{TwiceError: MiddlewareNextCallTwiceError(kind, callbackName)}
	}
	frame.NextCalled = true
	if downstream == nil {
		frame.NextSucceeded = true
		frame.NextResult = nil
		return NextCallAttempt{OK: true}
	}
	result, errText := downstream()
	if errText != "" {
		frame.DownstreamErr = errText
		return NextCallAttempt{DownstreamError: errText}
	}
	frame.NextSucceeded = true
	frame.NextResult = result
	return NextCallAttempt{OK: true, Result: result}
}

// ExecutionCallbackOutcome classifies what happens after a middleware callback returns/raises.
type ExecutionCallbackOutcome int

const (
	ExecOutcomeReturnResult ExecutionCallbackOutcome = iota // return callback's own result
	ExecOutcomePropagateDownstream                            // re-raise original downstream error
	ExecOutcomeReturnCachedNext                               // failure after next succeeded → return next_result
	ExecOutcomePropagateNextError                             // failure after next_called but not succeeded
	ExecOutcomeSkipToNext                                     // failure with next never called → call_at(index+1)
)

// ResolveExecutionCallbackException mirrors the except branches after callback(**kwargs).
// downstreamRaised means the exception is _DownstreamExecutionError.
// callbackRaised means the middleware frame itself raised (not downstream).
func ResolveExecutionCallbackException(frame ExecutionFrameState, downstreamRaised, callbackRaised bool) ExecutionCallbackOutcome {
	if downstreamRaised {
		return ExecOutcomePropagateDownstream
	}
	if !callbackRaised {
		return ExecOutcomeReturnResult
	}
	if frame.NextSucceeded {
		return ExecOutcomeReturnCachedNext
	}
	if frame.NextCalled {
		return ExecOutcomePropagateNextError
	}
	return ExecOutcomeSkipToNext
}

// ReportHookFailureLines returns the warning or debug line for a failure report attempt.
// first=true uses WARNING typography; false uses DEBUG again typography.
func ReportHookFailureLines(surface, hookName, callbackName, excText string, kwargs map[string]any, first bool) string {
	if !first {
		return HookFailureAgainDebug(surface, hookName, callbackName, excText)
	}
	keys := make([]string, 0, len(kwargs))
	for k := range kwargs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return HookFailureWarning(surface, hookName, callbackName, excText, keys)
}

// DecideHookFailureReport records into reported and returns (shouldWarn, line).
func DecideHookFailureReport(
	reported map[HookFailureKey]struct{},
	surface, hookName, module, qualName, callbackName, excType, excText string,
	kwargs map[string]any,
) (first bool, line string) {
	key := MakeHookFailureKey(hookName, module, qualName, excType, excText)
	first = ShouldReportHookFailure(reported, key)
	line = ReportHookFailureLines(surface, hookName, callbackName, formatExcDisplay(excType, excText), kwargs, first)
	return first, line
}

func formatExcDisplay(excType, excText string) string {
	// Official logs ``exc`` via %s — typically TypeError('msg') or just the message.
	// Prefer a stable fixture form when both parts are present.
	if excType == "" {
		return excText
	}
	if excText == "" {
		return excType
	}
	// If excText already looks like a full repr, keep it.
	if len(excText) >= len(excType) && excText[:len(excType)] == excType {
		return excText
	}
	return fmt.Sprintf("%s(%q)", excType, excText)
}

// ClearHookFailuresReported clears the warn-once set (unload side-effect fixture).
func ClearHookFailuresReported(reported map[HookFailureKey]struct{}) {
	for k := range reported {
		delete(reported, k)
	}
}

// EmptyMiddlewareChainMeansTerminal is true when no callbacks → call terminal only.
func EmptyMiddlewareChainMeansTerminal(callbackCount int) bool {
	return callbackCount == 0
}

// EventFailureSurface is surface= for event-bus delivery failures.
const EventFailureSurface = "Event"

// HookFailureSurface is the default surface= for hooks.
const HookFailureSurface = "Hook"
