package plugins

import (
	"fmt"
	"sort"
	"strings"
)

// TruthyStrings is utils.env.TRUTHY_STRINGS.
var TruthyStrings = map[string]struct{}{
	"1": {}, "true": {}, "yes": {}, "on": {},
}

// IsTruthyValue is utils.env.is_truthy_value.
func IsTruthyValue(value any, defaultVal bool) bool {
	if value == nil {
		return defaultVal
	}
	if s, ok := value.(string); ok {
		_, ok := TruthyStrings[strings.TrimSpace(strings.ToLower(s))]
		return ok
	}
	switch x := value.(type) {
	case bool:
		return x
	case int:
		return x != 0
	case int64:
		return x != 0
	case float64:
		return x != 0
	case []any:
		return len(x) != 0
	case map[string]any:
		return len(x) != 0
	default:
		return true // Python bool(other object) is True
	}
}

// EnvVarEnabledFixture is env_var_enabled over a fixture getenv (no live environ).
func EnvVarEnabledFixture(getenv func(string) string, name, defaultStr string) bool {
	if getenv == nil {
		return IsTruthyValue(defaultStr, false)
	}
	v := getenv(name)
	if v == "" && defaultStr != "" {
		v = defaultStr
	}
	return IsTruthyValue(v, false)
}

// RegistrationSkipReason explains why shell/outbound registration yields zero.
type RegistrationSkipReason string

const (
	SkipNone              RegistrationSkipReason = ""
	SkipSafeWorker        RegistrationSkipReason = "safe_worker"
	SkipSafeModeEnv       RegistrationSkipReason = "safe_mode_env"
	SkipNonDictConfig     RegistrationSkipReason = "non_dict_config"
	SkipNoTargets         RegistrationSkipReason = "no_targets"
)

// ShellHookSafeModeSkipMessage is the official info log for HERMES_SAFE_MODE shell hooks.
func ShellHookSafeModeSkipMessage() string {
	return "HERMES_SAFE_MODE=1 — shell-hook registration skipped"
}

// OutboundSafeModeSkipMessage is the official info log for HERMES_SAFE_MODE outbound webhooks.
func OutboundSafeModeSkipMessage() string {
	return "HERMES_SAFE_MODE=1 — outbound webhook registration skipped"
}

// DecideShellHookRegistration mirrors shell_hooks._hook_specs / register gate over fixtures.
// Does not register, spawn, or read live env.
func DecideShellHookRegistration(cfg any, safeWorker, hermesSafeMode bool) (specs []ShellHookSpec, complete bool, skip RegistrationSkipReason, skipMsg string) {
	if safeWorker {
		return nil, true, SkipSafeWorker, ""
	}
	if _, ok := cfg.(map[string]any); !ok {
		return nil, true, SkipNonDictConfig, ""
	}
	if hermesSafeMode {
		return nil, true, SkipSafeModeEnv, ShellHookSafeModeSkipMessage()
	}
	m := cfg.(map[string]any)
	parsed, complete, _ := ParseShellHooks(m["hooks"])
	if len(parsed) == 0 {
		return parsed, complete, SkipNoTargets, ""
	}
	return parsed, complete, SkipNone, ""
}

// DecideOutboundRegistration mirrors outbound_webhooks.register_from_config gate over fixtures.
// Parses targets when not skipped; never sends HTTP / never wires manager.
func DecideOutboundRegistration(cfg any, safeWorker, hermesSafeMode bool, secretOpts OutboundSecretOpts) (targets []OutboundWebhookTarget, skip RegistrationSkipReason, skipMsg string, warns []string) {
	if safeWorker {
		return nil, SkipSafeWorker, "", nil
	}
	m, ok := cfg.(map[string]any)
	if !ok {
		return nil, SkipNonDictConfig, "", nil
	}
	if hermesSafeMode {
		return nil, SkipSafeModeEnv, OutboundSafeModeSkipMessage(), nil
	}
	hooksCfg, _ := m["hooks"].(map[string]any)
	var outbound any
	if hooksCfg != nil {
		outbound = hooksCfg["outbound"]
	}
	if outbound != nil {
		if _, isList := asList(outbound); !isList {
			warns = append(warns, fmt.Sprintf("hooks.outbound must be a list of webhook targets; got %s", typeName(outbound)))
			return nil, SkipNoTargets, "", warns
		}
	}
	targets, w := ParseOutboundWebhookTargets(outbound, secretOpts)
	warns = append(warns, w...)
	if len(targets) == 0 {
		return nil, SkipNoTargets, "", warns
	}
	return targets, SkipNone, "", warns
}

// ShellHookCallbackShouldRun is the pre-spawn gate in _make_callback (fixture flags).
func ShellHookCallbackShouldRun(safeWorker, hostFeatureShellHooks bool) bool {
	return !safeWorker && hostFeatureShellHooks
}

// OutboundCallbackShouldRun is the pre-enqueue gate in outbound _make_callback.
func OutboundCallbackShouldRun(safeWorker bool) bool {
	return !safeWorker
}

// HostFeatureUnknownKeyError is host_feature_enabled KeyError typography.
func HostFeatureUnknownKeyError(feature string) string {
	return fmt.Sprintf("unknown host feature %s", pyQuote(feature))
}

// HostedShellHookRefusalMessage is host_feature_refusal default shape for shell_hooks.
func HostedShellHookRefusalMessage(what string) string {
	return fmt.Sprintf("%s is unavailable here because it uses this host's shell hooks", what)
}

// --- hermes hooks list typography (fixtures only; no config load) ---

// HooksListEmptyBothMessage is the no-hooks-and-no-outbound banner lines.
func HooksListEmptyBothMessage() string {
	return strings.Join([]string{
		"No shell hooks or outbound webhooks configured in ~/.hermes/config.yaml.",
		"See `hermes hooks --help` or",
		"    website/docs/user-guide/features/hooks.md",
		"for the config schema and worked examples.",
	}, "\n")
}

// HooksListNoShellMessage is printed when only outbound exists.
func HooksListNoShellMessage() string {
	return "No shell hooks configured in ~/.hermes/config.yaml."
}

// MatcherPart is hooks._matcher_part.
func MatcherPart(matcher string, hasMatcher bool) string {
	if !hasMatcher || matcher == "" {
		return ""
	}
	return fmt.Sprintf(" matcher=%s", pyQuote(matcher))
}

// FormatShellHookListLine is one shell-hook list row (command/matcher/timeout/status).
func FormatShellHookListLine(spec ShellHookSpec, allowlisted bool) string {
	status := "✗ not allowlisted"
	if allowlisted {
		status = "✓ allowed"
	}
	return fmt.Sprintf("    - %s%s (timeout=%ds, %s)",
		spec.Command, MatcherPart(spec.Matcher, spec.HasMatcher), spec.Timeout, status)
}

// FormatShellHooksListHeader is "Configured shell hooks (N total):".
func FormatShellHooksListHeader(n int) string {
	return fmt.Sprintf("Configured shell hooks (%d total):", n)
}

// FormatOutboundWebhooksListHeader is "Configured outbound webhooks (N total):".
func FormatOutboundWebhooksListHeader(n int) string {
	return fmt.Sprintf("Configured outbound webhooks (%d total):", n)
}

// FormatOutboundWebhookListBlock is the multi-line outbound list entry (signed/UNSIGNED only).
func FormatOutboundWebhookListBlock(t OutboundWebhookTarget) string {
	signed := "UNSIGNED"
	if t.HasSecret {
		signed = "signed"
	}
	return strings.Join([]string{
		fmt.Sprintf("  - %s", t.Label()),
		fmt.Sprintf("      url:     %s", t.URL),
		fmt.Sprintf("      events:  %s%s (timeout=%ds, %s)",
			strings.Join(t.Events, ", "), MatcherPart(t.Matcher, t.HasMatcher), t.Timeout, signed),
	}, "\n")
}

// GroupShellHooksByEvent sorts events and groups specs (hooks list layout).
func GroupShellHooksByEvent(specs []ShellHookSpec) []string {
	by := map[string][]ShellHookSpec{}
	for _, s := range specs {
		by[s.Event] = append(by[s.Event], s)
	}
	events := make([]string, 0, len(by))
	for e := range by {
		events = append(events, e)
	}
	sort.Strings(events)
	var lines []string
	lines = append(lines, FormatShellHooksListHeader(len(specs)), "")
	for _, e := range events {
		lines = append(lines, fmt.Sprintf("  [%s]", e))
		for _, s := range by[e] {
			lines = append(lines, FormatShellHookListLine(s, false))
		}
		lines = append(lines, "")
	}
	return lines
}

// ShellHookRegisteredInfo is the register-from-config info log shape (fixture; no register).
func ShellHookRegisteredInfo(spec ShellHookSpec) string {
	matcher := "None"
	if spec.HasMatcher {
		matcher = spec.Matcher
	}
	return fmt.Sprintf("shell hook registered: %s -> %s (matcher=%s, timeout=%ds, fail_closed=%s)",
		spec.Event, spec.Command, matcher, spec.Timeout, pyBool(spec.FailClosed))
}

// OutboundWebhookRegisteredInfo is the outbound register info log shape.
func OutboundWebhookRegisteredInfo(event string, t OutboundWebhookTarget) string {
	matcher := "None"
	if t.HasMatcher {
		matcher = t.Matcher
	}
	return fmt.Sprintf("outbound webhook registered: %s -> %s (matcher=%s, timeout=%ds)",
		event, t.Label(), matcher, t.Timeout)
}

func pyBool(v bool) string {
	if v {
		return "True"
	}
	return "False"
}
