package plugins

import (
	"fmt"
	"sort"
	"strings"
)

// PluginRegistration is the ownership-ledger handle shape from plugins_ledger.
// In-process stub only: Dispose runs the injected release at most once; it does
// not touch host registries, disk, or a plugin manager.
type PluginRegistration struct {
	Kind       string
	Key        string
	PluginKey  string
	Persistent bool
	HoldStream bool
	release    func()
	publish    func()
	disposed   bool
	onDispose  func(*PluginRegistration)
}

// NewPluginRegistration builds a handle with an optional release callback.
func NewPluginRegistration(kind, key, pluginKey string, release func(), opts ...RegistrationOption) *PluginRegistration {
	r := &PluginRegistration{
		Kind:      kind,
		Key:       key,
		PluginKey: pluginKey,
		release:   release,
	}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// RegistrationOption configures optional PluginRegistration fields.
type RegistrationOption func(*PluginRegistration)

// WithPersistent marks process-global host infrastructure (see #91701).
func WithPersistent(v bool) RegistrationOption {
	return func(r *PluginRegistration) { r.Persistent = v }
}

// WithHoldStream marks transform_llm_output hold_stream registrations.
func WithHoldStream(v bool) RegistrationOption {
	return func(r *PluginRegistration) { r.HoldStream = v }
}

// WithOnDispose sets the forget callback invoked after release (ledger forget).
func WithOnDispose(fn func(*PluginRegistration)) RegistrationOption {
	return func(r *PluginRegistration) { r.onDispose = fn }
}

// WithPublish sets the staged publish callback applied only after a successful load.
func WithPublish(fn func()) RegistrationOption {
	return func(r *PluginRegistration) { r.publish = fn }
}

// HasPublish reports whether a staged publish callback is set.
func (r *PluginRegistration) HasPublish() bool {
	return r != nil && r.publish != nil
}

// Active is official PluginRegistration.active.
func (r *PluginRegistration) Active() bool {
	return r != nil && !r.disposed
}

// Dispose is official PluginRegistration.dispose: release once; repeated calls
// are harmless. Does not write state outside the in-process handle.
func (r *PluginRegistration) Dispose() {
	if r == nil || r.disposed {
		return
	}
	r.disposed = true
	if r.release != nil {
		r.release()
	}
	if r.onDispose != nil {
		r.onDispose(r)
	}
}

// AbandonedLoadIgnoredWarning is the load-guard logger message when a registrar
// is called after PluginContext._load_abandoned.
func AbandonedLoadIgnoredWarning(pluginName, methodName string) string {
	return fmt.Sprintf("Plugin '%s' called %s() after its load timed out; ignored",
		pluginName, methodName)
}

// ShouldIgnoreRegistrar is the abandoned-load gate (true → no-op registrar).
func ShouldIgnoreRegistrar(loadAbandoned bool) bool {
	return loadAbandoned
}

// IsRegistrarSurfaceName reports whether a method name is guarded by
// ignore_registrars_after_abandoned_load (register_* / subscribe / on_unload).
func IsRegistrarSurfaceName(name string) bool {
	return strings.HasPrefix(name, "register_") || name == "subscribe" || name == "on_unload"
}

// RegistrarGuardNames filters and sorts surface method names the way
// ignore_registrars_after_abandoned_load collects them from an MRO fixture list.
// Does not reflect on live types or wrap methods.
func RegistrarGuardNames(surface []string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, name := range surface {
		if !IsRegistrarSurfaceName(name) {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}
