package plugins

import (
	"fmt"
	"strconv"
)

// BlockDirective is the fail-closed / policy veto shape {"action":"block","message":...}.
type BlockDirective struct {
	Action  string
	Message string
}

// AsMap returns the official dict shape.
func (b BlockDirective) AsMap() map[string]string {
	return map[string]string{"action": b.Action, "message": b.Message}
}

// PreToolCallTimeoutBlockDirective is the fail-closed timeout/still-running veto.
func PreToolCallTimeoutBlockDirective() BlockDirective {
	return BlockDirective{Action: "block", Message: PreToolCallTimeoutBlockMessage}
}

// PolicyErrorBlockDirective is official _policy_error_block_directive.
func PolicyErrorBlockDirective(hookName, callbackName, excType, excText string) BlockDirective {
	return BlockDirective{
		Action:  "block",
		Message: PolicyErrorBlockMessage(hookName, callbackName, excType, excText),
	}
}

// IsFailClosedHook reports whether hook_name is in _HOOK_TIMEOUT_FAIL_CLOSED_HOOKS.
func IsFailClosedHook(hookName string) bool {
	_, ok := HookTimeoutFailClosedHooks[hookName]
	return ok
}

// FailClosedBlockOnSkip returns the timeout block directive when the hook is
// fail-closed; ok=false for observer hooks (skip only).
func FailClosedBlockOnSkip(hookName string) (BlockDirective, bool) {
	if !IsFailClosedHook(hookName) {
		return BlockDirective{}, false
	}
	return PreToolCallTimeoutBlockDirective(), true
}

// FailClosedBlockOnRaise returns the policy-error block when fail-closed.
func FailClosedBlockOnRaise(hookName, callbackName, excType, excText string) (BlockDirective, bool) {
	if !IsFailClosedHook(hookName) {
		return BlockDirective{}, false
	}
	return PolicyErrorBlockDirective(hookName, callbackName, excType, excText), true
}

// HoldStreamIgnoredWarning is track_hook typography when hold_stream is set on
// a non-STREAM_HOLDING_HOOK name.
func HoldStreamIgnoredWarning(pluginName, hookName string) string {
	return fmt.Sprintf(
		"Plugin '%s' set hold_stream on '%s'; only %s rewrites the reply, ignored",
		pluginName, hookName, StreamHoldingHook)
}

// ShouldApplyHoldStream is track_hook's gate: hold_stream sticks only on STREAM_HOLDING_HOOK.
func ShouldApplyHoldStream(hookName string, holdStream bool) bool {
	return holdStream && hookName == StreamHoldingHook
}

// SelectHeldTransformIDs mirrors held_transforms selection over fixtures:
// if any registration has HoldStream, return the callback IDs listed for
// STREAM_HOLDING_HOOK; else nil. No live callables / manager.
func SelectHeldTransformIDs(
	ownership map[string][]*PluginRegistration,
	hookCallbacks map[string][]string, // hook name → fixture callback ids
) []string {
	if !HoldsStreamFromRegistrations(flattenOwnership(ownership)) {
		return nil
	}
	ids := hookCallbacks[StreamHoldingHook]
	if len(ids) == 0 {
		return nil
	}
	out := make([]string, len(ids))
	copy(out, ids)
	return out
}

func flattenOwnership(ownership map[string][]*PluginRegistration) []*PluginRegistration {
	var out []*PluginRegistration
	for _, owned := range ownership {
		out = append(out, owned...)
	}
	return out
}

// FirstHeldTransformRewrite picks the first non-empty string result from a
// fixture transform result list (run_held_transforms rewrite half).
// failed=true when no rewrite and any callback was marked failed.
func FirstHeldTransformRewrite(results []any, anyFailed bool) (rewrite string, failed bool) {
	for _, ret := range results {
		s, ok := ret.(string)
		if ok && s != "" {
			return s, false
		}
	}
	return "", anyFailed
}

// AsyncHookTimedOutWarning is ainvoke_hook's TimeoutError typography (%.0fs).
func AsyncHookTimedOutWarning(hookName, callbackName string, timeout float64) string {
	return fmt.Sprintf("Hook '%s' callback %s timed out after %ss",
		hookName, callbackName, strconv.FormatFloat(timeout, 'f', 0, 64))
}
