package plugins

import (
	"fmt"
	"sort"
	"strings"
)

// SupportedManifestVersion is official SUPPORTED_MANIFEST_VERSION.
const SupportedManifestVersion = 2

// Official _KNOWN_MANIFEST_FIELDS (v0.23.6).
var knownManifestFields = map[string]struct{}{
	"name": {}, "version": {}, "description": {}, "author": {}, "requires_env": {},
	"provides_tools": {}, "provides_hooks": {}, "kind": {}, "hooks": {}, "label": {},
	"optional_env": {}, "platforms": {}, "external_dependencies": {}, "pip_dependencies": {},
	"provides_browser_providers": {}, "provides_web_providers": {}, "manifest_version": {},
	"api_version": {}, "requires_plugins": {}, "python_dependencies": {}, "config_schema": {},
	"license": {}, "homepage": {}, "tags": {}, "capabilities": {}, "emits": {}, "listens": {},
	"hermes": {}, "depends": {}, "requires_hermes": {}, "python_runtime": {}, "provides_locales": {},
	"requires_auth": {}, "oauth": {}, "config_keys": {},
}

// KnownManifestFields returns sorted official known plugin.yaml field names.
func KnownManifestFields() []string {
	out := make([]string, 0, len(knownManifestFields))
	for k := range knownManifestFields {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// UnknownManifestFields returns sorted unknown top-level keys (forward-compat surface).
func UnknownManifestFields(data map[string]any) []string {
	if data == nil {
		return nil
	}
	var out []string
	for k := range data {
		if _, ok := knownManifestFields[k]; !ok {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// UnknownManifestFieldsWarning is official unknown-field warning body
// ("Plugin %s: unknown manifest field(s) ignored: …"). Empty when none.
// For v1 (manifest_version < 2) official logs at debug; callers decide level.
func UnknownManifestFieldsWarning(pluginKey string, data map[string]any) string {
	unknown := UnknownManifestFields(data)
	if len(unknown) == 0 {
		return ""
	}
	return fmt.Sprintf("Plugin %s: unknown manifest field(s) ignored: %s "+
		"(newer manifest schema or typo; plugin still loads)",
		pluginKey, strings.Join(unknown, ", "))
}

// ManifestVersionInt is official _manifest_int for manifest_version
// (absent → 1; non-int → fallback 1).
func ManifestVersionInt(data map[string]any) int {
	if data == nil {
		return 1
	}
	raw, ok := data["manifest_version"]
	if !ok || raw == nil {
		return 1
	}
	switch v := raw.(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	case string:
		var n int
		if _, err := fmt.Sscanf(strings.TrimSpace(v), "%d", &n); err == nil {
			return n
		}
		return 1
	default:
		return 1
	}
}
