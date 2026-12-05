package plugins

import (
	"fmt"
	"sort"
	"strings"
)

// ConfigKeyPath is official plugins_manifest._config_key_path: dotted path with
// at least two non-empty segments, else "".
func ConfigKeyPath(item any) string {
	s, ok := item.(string)
	if !ok {
		return ""
	}
	parts := strings.Split(strings.TrimSpace(s), ".")
	if len(parts) < 2 {
		return ""
	}
	for _, p := range parts {
		if p == "" {
			return ""
		}
	}
	return strings.Join(parts, ".")
}

// ManifestConfigKeys is official manifest_config_keys: valid dotted paths only
// (malformed entries skipped). Read-only; no logger side channel required.
func ManifestConfigKeys(data map[string]any) []string {
	if data == nil {
		return nil
	}
	raw, ok := data["config_keys"]
	if !ok {
		return nil
	}
	list, ok := raw.([]any)
	if !ok {
		if ss, ok := raw.([]string); ok {
			var out []string
			for _, s := range ss {
				if p := ConfigKeyPath(s); p != "" {
					out = append(out, p)
				}
			}
			return out
		}
		return nil
	}
	var out []string
	for _, item := range list {
		if p := ConfigKeyPath(item); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// ValidateConfigSchemaSettings is official validate_config_schema: actionable
// warning strings for settings vs config_schema (never raises / never blocks).
func ValidateConfigSchemaSettings(pluginID string, schema, settings map[string]any) []string {
	var warnings []string
	if schema == nil || settings == nil {
		return warnings
	}
	// Stable key order for deterministic tests (official dict order; we sort).
	keys := make([]string, 0, len(schema))
	for k := range schema {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, skey := range keys {
		spec, ok := schema[skey].(map[string]any)
		if !ok {
			continue
		}
		if _, present := settings[skey]; !present {
			req, _ := spec["required"].(bool)
			if req {
				if _, hasDefault := spec["default"]; !hasDefault {
					warnings = append(warnings,
						fmt.Sprintf("plugins.entries.%s.settings.%s is required by the plugin's config_schema but is not set",
							pluginID, skey))
				}
			}
			continue
		}
		stypeRaw := spec["type"]
		if stypeRaw == nil {
			continue
		}
		stype := fmt.Sprint(stypeRaw)
		expectedOK := schemaTypeMatches(settings[skey], stype)
		if !expectedOK {
			// Only warn when the type name is known (official: unknown → skip).
			if !configSchemaTypes[strings.ToLower(strings.TrimSpace(stype))] {
				continue
			}
			warnings = append(warnings,
				fmt.Sprintf("plugins.entries.%s.settings.%s should be %s (got %s)",
					pluginID, skey, stype, goTypeName(settings[skey])))
		}
	}
	return warnings
}

func schemaTypeMatches(value any, stype string) bool {
	switch strings.ToLower(strings.TrimSpace(stype)) {
	case "str", "string", "secret":
		_, ok := value.(string)
		return ok
	case "int", "integer":
		switch value.(type) {
		case int, int8, int16, int32, int64:
			return true
		default:
			return false
		}
	case "float", "number":
		switch value.(type) {
		case float32, float64, int, int8, int16, int32, int64:
			return true
		default:
			return false
		}
	case "bool", "boolean":
		_, ok := value.(bool)
		return ok
	case "list", "array":
		switch value.(type) {
		case []any, []string:
			return true
		default:
			return false
		}
	case "dict", "object":
		_, ok := value.(map[string]any)
		return ok
	default:
		return true // unknown type: skip check
	}
}

func goTypeName(v any) string {
	switch v.(type) {
	case nil:
		return "NoneType"
	case bool:
		return "bool"
	case string:
		return "str"
	case int, int8, int16, int32, int64:
		return "int"
	case float32, float64:
		return "float"
	case []any, []string:
		return "list"
	case map[string]any:
		return "dict"
	default:
		return fmt.Sprintf("%T", v)
	}
}
