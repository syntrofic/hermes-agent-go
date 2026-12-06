package plugins

import (
	"fmt"
	"sort"
	"strconv"
)

// Hook callback timeout constants (hermes_cli.plugins_dispatch).
const (
	HookCallbackTimeoutSecs    = 30.0
	MaxHookCallbackTimeoutSecs = 600.0
)

// MiddlewareSchemaVersion is hermes_cli.middleware.MIDDLEWARE_SCHEMA_VERSION.
const MiddlewareSchemaVersion = "hermes.middleware.v1"

// Valid middleware kind names (hermes_cli.middleware.VALID_MIDDLEWARE).
const (
	ToolRequestMiddleware    = "tool_request"
	ToolExecutionMiddleware  = "tool_execution"
	LLMRequestMiddleware     = "llm_request"
	LLMExecutionMiddleware   = "llm_execution"
)

// ValidMiddleware mirrors VALID_MIDDLEWARE.
var ValidMiddleware = map[string]struct{}{
	ToolRequestMiddleware: {}, ToolExecutionMiddleware: {},
	LLMRequestMiddleware: {}, LLMExecutionMiddleware: {},
}

// IsValidMiddlewareName reports membership in VALID_MIDDLEWARE.
func IsValidMiddlewareName(name string) bool {
	_, ok := ValidMiddleware[name]
	return ok
}

// SortedValidMiddlewareNames returns sorted middleware names for warnings.
func SortedValidMiddlewareNames() []string {
	out := make([]string, 0, len(ValidMiddleware))
	for k := range ValidMiddleware {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// UnknownMiddlewareWarning is UnknownCallbackWarning for kind=middleware.
func UnknownMiddlewareWarning(pluginName, key string) string {
	return UnknownCallbackWarning(pluginName, "middleware", key, SortedValidMiddlewareNames())
}

// HookCallbackTimeoutResult is ResolveHookCallbackTimeout over a fixture plugins cfg.
type HookCallbackTimeoutResult struct {
	Timeout float64
	Warning string
}

// ResolveHookCallbackTimeout is _resolve_hook_callback_timeout over fixture config.
// pluginsCfg is the ``plugins`` mapping (or nil). No load_config / no disk.
// <=0 disables the threaded path (returned as-is); <0 resets to default with warning.
func ResolveHookCallbackTimeout(pluginsCfg any) HookCallbackTimeoutResult {
	defaultTimeout := HookCallbackTimeoutSecs
	m, ok := pluginsCfg.(map[string]any)
	if !ok || m == nil {
		return HookCallbackTimeoutResult{Timeout: defaultTimeout}
	}
	raw, exists := m["hook_callback_timeout"]
	if !exists || raw == nil {
		return HookCallbackTimeoutResult{Timeout: defaultTimeout}
	}
	timeout, err := toFloat64(raw)
	if err != nil {
		return HookCallbackTimeoutResult{
			Timeout: defaultTimeout,
			Warning: fmt.Sprintf(
				"plugins.hook_callback_timeout is not a number; using default %gs",
				defaultTimeout),
		}
	}
	if timeout < 0 {
		return HookCallbackTimeoutResult{
			Timeout: defaultTimeout,
			Warning: fmt.Sprintf(
				"plugins.hook_callback_timeout=%g is negative; using default %gs",
				timeout, defaultTimeout),
		}
	}
	if timeout > MaxHookCallbackTimeoutSecs {
		return HookCallbackTimeoutResult{
			Timeout: MaxHookCallbackTimeoutSecs,
			Warning: fmt.Sprintf(
				"plugins.hook_callback_timeout=%g exceeds max %gs; clamping",
				timeout, MaxHookCallbackTimeoutSecs),
		}
	}
	return HookCallbackTimeoutResult{Timeout: timeout}
}

// ThreadedHookPathEnabled is whether timeout > 0 enables the bounded threaded path.
func ThreadedHookPathEnabled(timeout float64) bool {
	return timeout > 0
}

// TrackCallbackAdmit is the unknown-key branch of _track_callback (no append / no lease).
type TrackCallbackAdmit struct {
	Known   bool
	Warning string // non-empty when unknown
	Debug   string // always the registered debug line
}

// AdmitTrackedCallback returns warning/debug typography for a track attempt (fixture).
func AdmitTrackedCallback(pluginName, kind, key string, valid map[string]struct{}) TrackCallbackAdmit {
	names := make([]string, 0, len(valid))
	for k := range valid {
		names = append(names, k)
	}
	sort.Strings(names)
	out := TrackCallbackAdmit{
		Known: true,
		Debug: PluginRegisteredDebug(pluginName, kind, key),
	}
	if _, ok := valid[key]; !ok {
		out.Known = false
		out.Warning = UnknownCallbackWarning(pluginName, kind, key, names)
	}
	return out
}

// SetHookSuppressedUntil records suppression deadline (fixture; no workers).
func SetHookSuppressedUntil(st *HookTimeoutState, supp HookSuppressionKey, until float64) {
	if st.SuppressedUntil == nil {
		st.SuppressedUntil = map[HookSuppressionKey]float64{}
	}
	st.SuppressedUntil[supp] = until
}

// SuppressionDeadlineAfterTimeout is now + HookTimeoutSuppressionSeconds.
func SuppressionDeadlineAfterTimeout(now float64) float64 {
	return now + HookTimeoutSuppressionSeconds
}

// MiddlewarePayloadDefaults is middleware_payload() setdefault over a fixture kwargs map.
func MiddlewarePayloadDefaults(kwargs map[string]any) map[string]any {
	out := EnsureTelemetrySchemaVersion("", kwargs)
	if _, ok := out["middleware_schema_version"]; !ok {
		out["middleware_schema_version"] = MiddlewareSchemaVersion
	}
	return out
}

func toFloat64(v any) (float64, error) {
	switch x := v.(type) {
	case float64:
		return x, nil
	case float32:
		return float64(x), nil
	case int:
		return float64(x), nil
	case int64:
		return float64(x), nil
	case string:
		return strconv.ParseFloat(x, 64)
	default:
		return 0, fmt.Errorf("not a number")
	}
}
