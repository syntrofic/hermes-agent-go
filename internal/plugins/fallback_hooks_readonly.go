package plugins

import (
	"fmt"
)

// HookSource is the dual-kind memory/general hook identity (name, resolved path).
type HookSource struct {
	Name string
	Path string
}

// HookSourceKey builds a HookSource from HookSourceOf inputs.
func HookSourceKey(name, sourceFile string) (HookSource, bool) {
	n, path, ok := HookSourceOf(name, sourceFile)
	if !ok {
		return HookSource{}, false
	}
	return HookSource{Name: n, Path: path}, true
}

// LoadedHookFixture is a minimal loaded-plugin row for ownership checks
// (enabled + hook source). No module import/exec.
type LoadedHookFixture struct {
	Name      string
	ModuleFile string
	Enabled   bool
}

// MemoryHookSourceOwned is the ownership half of _register_fallback_hook:
// true when any enabled loaded plugin shares hook_source.
func MemoryHookSourceOwned(hookSource HookSource, loaded []LoadedHookFixture) bool {
	for _, lp := range loaded {
		if !lp.Enabled {
			continue
		}
		src, ok := HookSourceKey(lp.Name, lp.ModuleFile)
		if ok && src == hookSource {
			return true
		}
	}
	return false
}

// DropFallbackHooks is official _drop_fallback_hooks over a fixture map:
// pop the group and Dispose each handle. Returns remaining map and disposed
// count. Nil hookSource → no-op. In-process only.
func DropFallbackHooks(
	memoryHooks map[HookSource][]*PluginRegistration,
	hookSource *HookSource,
) (map[HookSource][]*PluginRegistration, int) {
	if hookSource == nil || memoryHooks == nil {
		return memoryHooks, 0
	}
	handles, ok := memoryHooks[*hookSource]
	if !ok {
		return memoryHooks, 0
	}
	out := make(map[HookSource][]*PluginRegistration, len(memoryHooks))
	for k, v := range memoryHooks {
		if k == *hookSource {
			continue
		}
		out[k] = v
	}
	n := 0
	for _, h := range handles {
		if h != nil && h.Active() {
			h.Dispose()
			n++
		} else if h != nil {
			h.Dispose() // idempotent
		}
	}
	return out, n
}

// AppendFallbackHook records a handle under hook_source (fixture ledger).
// When owned is true the handle should already be inert (no-op release);
// this helper only appends — it does not register hooks with a manager.
func AppendFallbackHook(
	memoryHooks map[HookSource][]*PluginRegistration,
	hookSource HookSource,
	handle *PluginRegistration,
) map[HookSource][]*PluginRegistration {
	if memoryHooks == nil {
		memoryHooks = map[HookSource][]*PluginRegistration{}
	}
	memoryHooks[hookSource] = append(memoryHooks[hookSource], handle)
	return memoryHooks
}

// NewInertFallbackHandle is the owned-path handle from _register_fallback_hook
// (track with lambda: None release).
func NewInertFallbackHandle(hookName, pluginKey string) *PluginRegistration {
	return NewPluginRegistration("hook", hookName, pluginKey, func() {})
}

// DisposeRegistrations is official _dispose_registrations: reverse order,
// best-effort. Returns warning lines for injected release panics are not
// modeled; callers inject release funcs that do not panic in tests.
func DisposeRegistrations(registrations []*PluginRegistration) {
	for i := len(registrations) - 1; i >= 0; i-- {
		r := registrations[i]
		if r == nil {
			continue
		}
		r.Dispose()
	}
}

// FailedUnloadRegistrationWarning is the defensive unload cleanup typography.
func FailedUnloadRegistrationWarning(pluginKey, key string, errText string) string {
	return fmt.Sprintf("Failed to unload plugin registration %s/%s: %s", pluginKey, key, errText)
}

// UnloadTargetKeys is official _unload_target_keys over fixture key sets:
// exact key match in ownership or plugins, else name match against plugins.
func UnloadTargetKeys(
	requested string,
	ownershipKeys map[string]struct{},
	pluginsByKey map[string]string, // key → manifest name
) map[string]struct{} {
	if _, ok := ownershipKeys[requested]; ok {
		return map[string]struct{}{requested: {}}
	}
	if _, ok := pluginsByKey[requested]; ok {
		return map[string]struct{}{requested: {}}
	}
	out := map[string]struct{}{}
	for key, name := range pluginsByKey {
		if name == requested {
			out[key] = struct{}{}
		}
	}
	return out
}

// CollectTargetedUnloadRegistrations gathers order entries for target keys plus
// active persistent ownership rows (targeted unload path). Fixture-only.
func CollectTargetedUnloadRegistrations(
	order []*PluginRegistration,
	ownership map[string][]*PluginRegistration,
	targetKeys map[string]struct{},
) []*PluginRegistration {
	var out []*PluginRegistration
	seen := map[*PluginRegistration]struct{}{}
	for _, r := range order {
		if r == nil {
			continue
		}
		if _, ok := targetKeys[r.PluginKey]; ok {
			out = append(out, r)
			seen[r] = struct{}{}
		}
	}
	for key := range targetKeys {
		for _, r := range ownership[key] {
			if r == nil || !r.Persistent || !r.Active() {
				continue
			}
			if _, ok := seen[r]; ok {
				continue
			}
			out = append(out, r)
			seen[r] = struct{}{}
		}
	}
	return out
}
