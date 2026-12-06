package plugins

// RemoveCallbackFromBag mirrors _remove_callback over a CallbackBag of fixture ids:
// drop the last matching callbackID for key; pop the key when empty. No live manager.
func RemoveCallbackFromBag(bag CallbackBag, key, callbackID string) CallbackBag {
	if bag == nil {
		return nil
	}
	out := CallbackBag{}
	for k, ids := range bag {
		if k != key {
			cp := make([]string, len(ids))
			copy(cp, ids)
			out[k] = cp
			continue
		}
		next, removed := removeLastStringID(ids, callbackID)
		if !removed {
			cp := make([]string, len(ids))
			copy(cp, ids)
			out[k] = cp
			continue
		}
		if len(next) > 0 {
			out[k] = next
		}
	}
	return out
}

func removeLastStringID(ids []string, target string) ([]string, bool) {
	for i := len(ids) - 1; i >= 0; i-- {
		if ids[i] == target {
			out := append(append([]string{}, ids[:i]...), ids[i+1:]...)
			return out, true
		}
	}
	return ids, false
}

// RestoreValue mirrors _restore_value over comparable fixture values: restore
// previous only when currentStill is still the active value. No manager setattr.
func RestoreValue[T comparable](currentStill, expectedCurrent, previous T) (T, bool) {
	if currentStill != expectedCurrent {
		var zero T
		return zero, false
	}
	return previous, true
}

// UnloadScopedPlan is _unload_scoped selection without dispose/forget/reset.
type UnloadScopedPlan struct {
	UnloadAll     bool
	TargetKeys    map[string]struct{}
	Registrations []*PluginRegistration
	Found         bool
}

// PlanUnloadScoped mirrors _unload_scoped key/registration selection.
// pluginRequested == nil → unload-all (order snapshot only). Otherwise targeted
// keys + persistent extras. Does not dispose, forget, clear, or write.
func PlanUnloadScoped(
	pluginRequested *string,
	ownershipKeys map[string]struct{},
	pluginsByKey map[string]string,
	order []*PluginRegistration,
	ownership map[string][]*PluginRegistration,
) UnloadScopedPlan {
	if pluginRequested == nil {
		keys := map[string]struct{}{}
		for k := range ownershipKeys {
			keys[k] = struct{}{}
		}
		for k := range pluginsByKey {
			keys[k] = struct{}{}
		}
		regs := make([]*PluginRegistration, 0, len(order))
		for _, r := range order {
			if r != nil {
				regs = append(regs, r)
			}
		}
		return UnloadScopedPlan{
			UnloadAll: true, TargetKeys: keys, Registrations: regs,
			Found: len(keys) > 0 || len(regs) > 0,
		}
	}
	keys := UnloadTargetKeys(*pluginRequested, ownershipKeys, pluginsByKey)
	regs := CollectTargetedUnloadRegistrations(order, ownership, keys)
	return UnloadScopedPlan{
		UnloadAll: false, TargetKeys: keys, Registrations: regs,
		Found: len(keys) > 0 || len(regs) > 0,
	}
}
