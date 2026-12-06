package plugins

import (
	"fmt"
	"strings"
)

// PlanTrackRegistration mirrors _track_registration over fixture ledgers:
// append to ownership; non-persistent also append to order. Does not dispose,
// write disk, or talk to a live manager. onDispose is left unset (forget is
// covered by ForgetRegistrations separately).
func PlanTrackRegistration(
	ownership map[string][]*PluginRegistration,
	order []*PluginRegistration,
	kind, key, pluginKey string,
	persistent bool,
) (reg *PluginRegistration, newOwnership map[string][]*PluginRegistration, newOrder []*PluginRegistration) {
	reg = NewPluginRegistration(kind, key, pluginKey, nil, WithPersistent(persistent))
	if ownership == nil {
		newOwnership = map[string][]*PluginRegistration{}
	} else {
		newOwnership = cloneOwnership(ownership)
	}
	newOwnership[pluginKey] = append(newOwnership[pluginKey], reg)
	newOrder = order
	if !persistent {
		newOrder = append(append([]*PluginRegistration{}, order...), reg)
	} else if order != nil {
		newOrder = append([]*PluginRegistration{}, order...)
	}
	return reg, newOwnership, newOrder
}

func cloneOwnership(in map[string][]*PluginRegistration) map[string][]*PluginRegistration {
	out := make(map[string][]*PluginRegistration, len(in))
	for k, v := range in {
		cp := make([]*PluginRegistration, len(v))
		copy(cp, v)
		out[k] = cp
	}
	return out
}

// ContextReferenceShouldReclaim is the reclaim half of _track_context_reference:
// true when no active context_reference with the same prefix exists for this plugin.
func ContextReferenceShouldReclaim(owned []*PluginRegistration, prefix string) bool {
	for _, r := range owned {
		if r != nil && r.Active() && r.Kind == "context_reference" && r.Key == prefix {
			return false
		}
	}
	return true
}

// NormalizeContextReferencePrefix lowercases and strips a provider.prefix fixture.
func NormalizeContextReferencePrefix(prefix string) string {
	return strings.ToLower(strings.TrimSpace(prefix))
}

// WrongTypeRegisterWarning is PluginContext._wrong_type typography.
func WrongTypeRegisterWarning(pluginName, article, label, baseClassName string) string {
	return fmt.Sprintf(
		"Plugin '%s' tried to register %s %s that does not inherit from %s. Ignoring.",
		pluginName, article, label, baseClassName)
}

// RefuseRegisterError is PluginContext._refuse ValueError typography.
func RefuseRegisterError(pluginName, what string) string {
	return fmt.Sprintf("Plugin '%s' tried to register %s.", pluginName, what)
}

// OnUnloadMustBeCallableError is on_unload TypeError typography.
func OnUnloadMustBeCallableError() string {
	return "on_unload callback must be callable"
}

// SpawnTaskExpectsCoroutineError is spawn_task TypeError typography.
func SpawnTaskExpectsCoroutineError() string {
	return "spawn_task expects a coroutine"
}

// PlanTrackCallback mirrors _track_callback over a CallbackBag of fixture ids:
// AdmitTrackedCallback + append callbackID under key. Does not lease a live remove.
func PlanTrackCallback(
	bag CallbackBag,
	pluginName, kind, key, callbackID string,
	valid map[string]struct{},
) (newBag CallbackBag, admit TrackCallbackAdmit) {
	admit = AdmitTrackedCallback(pluginName, kind, key, valid)
	if bag == nil {
		newBag = CallbackBag{}
	} else {
		newBag = CallbackBag{}
		for k, ids := range bag {
			cp := make([]string, len(ids))
			copy(cp, ids)
			newBag[k] = cp
		}
	}
	newBag[key] = append(newBag[key], callbackID)
	return newBag, admit
}

// EvictStalePersistentPlan is eviction selection + info typography (no dispose).
type EvictStalePersistentPlan struct {
	Stale     []*PluginRegistration
	InfoLines []string
}

// PlanEvictStalePersistent selects stale parked handles and builds info lines.
// Does not dispose or clear carryover.
func PlanEvictStalePersistent(parked, currentActive []*PluginRegistration) EvictStalePersistentPlan {
	stale := EvictStalePersistent(parked, currentActive)
	lines := make([]string, 0, len(stale))
	for _, r := range stale {
		if r == nil {
			continue
		}
		lines = append(lines, EvictPersistentInfoLine(r.Kind, r.Key, r.PluginKey))
	}
	return EvictStalePersistentPlan{Stale: stale, InfoLines: lines}
}
