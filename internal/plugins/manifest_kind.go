package plugins

import (
	"fmt"
	"sort"
	"strings"
)

// Official _VALID_PLUGIN_KINDS (plugins_manifest.py).
var validPluginKinds = map[string]struct{}{
	"standalone": {}, "backend": {}, "exclusive": {},
	"platform": {}, "model-provider": {},
}

// ValidPluginKinds returns sorted official kind names.
func ValidPluginKinds() []string {
	out := make([]string, 0, len(validPluginKinds))
	for k := range validPluginKinds {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// DetectKindFromSource is official _detect_kind_from_source: memory/cron/
// computer-use markers → exclusive; register_provider+ProviderProfile →
// model-provider; else "". Pure string scan — no import / no file I/O.
func DetectKindFromSource(sourceText string) string {
	exclusiveMarkers := []string{
		"register_memory_provider", "MemoryProvider",
		"register_cron_scheduler", "CronScheduler",
		"register_computer_use_provider", "ComputerUseProvider",
	}
	for _, m := range exclusiveMarkers {
		if strings.Contains(sourceText, m) {
			return "exclusive"
		}
	}
	if strings.Contains(sourceText, "register_provider") &&
		strings.Contains(sourceText, "ProviderProfile") {
		return "model-provider"
	}
	return ""
}

// NormalizePluginKind maps a raw kind to a valid kind (unknown → standalone).
// Does not auto-detect from source (see ManifestKind).
func NormalizePluginKind(raw any) string {
	kind := "standalone"
	if s, ok := raw.(string); ok {
		kind = strings.ToLower(strings.TrimSpace(s))
	}
	if _, ok := validPluginKinds[kind]; !ok {
		return "standalone"
	}
	return kind
}

// UnknownPluginKindWarning is the official unknown-kind warning typography
// (logger message body without the "Plugin %s: " prefix).
func UnknownPluginKindWarning(raw any) string {
	kind := "standalone"
	if s, ok := raw.(string); ok {
		kind = strings.ToLower(strings.TrimSpace(s))
	} else if raw == nil {
		return ""
	} else {
		// non-string → treated as standalone without the unknown-kind warn path
		// official: kind = "standalone" when not isinstance str; no warning.
		return ""
	}
	if _, ok := validPluginKinds[kind]; ok {
		return ""
	}
	return fmt.Sprintf("unknown kind '%v' (valid: %s); treating as 'standalone'",
		raw, strings.Join(ValidPluginKinds(), ", "))
}

// ManifestKind is official _manifest_kind without filesystem reads: pass
// sourceText (e.g. first 8KiB of __init__.py) when available. Auto-detect runs
// only when kind was undeclared and normalized kind is standalone.
func ManifestKind(data map[string]any, sourceText string) string {
	_, declared := data["kind"]
	raw := data["kind"]
	if !declared {
		raw = "standalone"
	}
	kind := NormalizePluginKind(raw)
	if kind == "standalone" && !declared {
		if detected := DetectKindFromSource(sourceText); detected != "" {
			return detected
		}
	}
	return kind
}

// EnvNameList is official _env_name_list: only a list declares env names.
func EnvNameList(value any) []any {
	if list, ok := value.([]any); ok {
		return list
	}
	return nil
}

// ManifestKey is official manifest_key: path-derived key, else name.
func ManifestKey(key, name string) string {
	if key != "" {
		return key
	}
	return name
}

// RequiresHermesError is official requires_hermes_error typography with an
// explicit running version (no version_info / no real-home probe).
func RequiresHermesError(spec, current string) string {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return ""
	}
	if versionSatisfies(spec, current) {
		return ""
	}
	return fmt.Sprintf("requires hermes %s, running %s", spec, current)
}

// VersionSatisfies exports official version_satisfies for callers/tests.
func VersionSatisfies(spec, current string) bool {
	return versionSatisfies(spec, current)
}
