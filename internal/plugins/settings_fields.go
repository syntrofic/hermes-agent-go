package plugins

import (
	"fmt"
	"sort"
	"strings"
)

// BuildSettingsFields is official plugin_settings_fields over explicit schema +
// current settings + env presence map (no load_config / no ~/.hermes/.env).
// Secret fields never carry values — only env + has_value.
func BuildSettingsFields(pluginID string, schema map[string]any, current map[string]any, envHas map[string]bool) []map[string]any {
	if schema == nil {
		return nil
	}
	if current == nil {
		current = map[string]any{}
	}
	var fields []map[string]any
	// stable key order
	keys := make([]string, 0, len(schema))
	for k := range schema {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		spec, ok := schema[key].(map[string]any)
		if !ok {
			continue
		}
		if _, err := PluginRelativeSegments(key); err != nil {
			continue
		}
		kind := settingsFieldType(spec)
		label := key
		if l, _ := spec["label"].(string); strings.TrimSpace(l) != "" {
			label = l
		} else if l, _ := spec["title"].(string); strings.TrimSpace(l) != "" {
			label = l
		}
		field := map[string]any{
			"key": key, "type": kind, "label": label,
			"description": fmt.Sprint(nilToEmpty(spec["description"])),
			"required":    boolFrom(spec["required"]),
		}
		if kind == "secret" {
			env := SecretEnvName(pluginID, key, spec)
			field["env"] = env
			field["masked"] = true
			field["has_value"] = envHas[env]
		} else {
			if kind == "enum" {
				choices := spec["choices"]
				if choices == nil {
					choices = spec["enum"]
				}
				var ch []string
				switch xs := choices.(type) {
				case []any:
					for _, c := range xs {
						ch = append(ch, fmt.Sprint(c))
					}
				case []string:
					ch = append(ch, xs...)
				}
				field["choices"] = ch
			}
			if _, ok := spec["default"]; ok {
				field["default"] = spec["default"]
			}
			if v, ok := current[key]; ok {
				field["value"] = v
			} else if _, ok := spec["default"]; ok {
				field["value"] = spec["default"]
			} else {
				field["value"] = nil
			}
		}
		fields = append(fields, field)
	}
	return fields
}

func settingsFieldType(spec map[string]any) string {
	if b, ok := spec["secret"].(bool); ok && b {
		return "secret"
	}
	return SettingsFieldType(spec)
}

func boolFrom(v any) bool {
	b, _ := v.(bool)
	return b
}

// BuildSettingsFieldsOrdered is BuildSettingsFields with an explicit key order
// (manifest insertion order). Empty order falls back to sorted keys.
func BuildSettingsFieldsOrdered(pluginID string, schema map[string]any, order []string, current map[string]any, envHas map[string]bool) []map[string]any {
	if schema == nil {
		return nil
	}
	if current == nil {
		current = map[string]any{}
	}
	keys := append([]string(nil), order...)
	if len(keys) == 0 {
		for k := range schema {
			keys = append(keys, k)
		}
		sort.Strings(keys)
	}
	var fields []map[string]any
	seen := map[string]bool{}
	for _, key := range keys {
		if seen[key] {
			continue
		}
		spec, ok := schema[key].(map[string]any)
		if !ok {
			continue
		}
		seen[key] = true
		if _, err := PluginRelativeSegments(key); err != nil {
			continue
		}
		kind := settingsFieldType(spec)
		label := key
		if l, _ := spec["label"].(string); strings.TrimSpace(l) != "" {
			label = l
		} else if l, _ := spec["title"].(string); strings.TrimSpace(l) != "" {
			label = l
		}
		field := map[string]any{
			"key": key, "type": kind, "label": label,
			"description": fmt.Sprint(nilToEmpty(spec["description"])),
			"required":    boolFrom(spec["required"]),
		}
		if kind == "secret" {
			env := SecretEnvName(pluginID, key, spec)
			field["env"] = env
			field["masked"] = true
			field["has_value"] = envHas[env]
		} else {
			if kind == "enum" {
				choices := spec["choices"]
				if choices == nil {
					choices = spec["enum"]
				}
				var ch []string
				switch xs := choices.(type) {
				case []any:
					for _, c := range xs {
						ch = append(ch, fmt.Sprint(c))
					}
				case []string:
					ch = append(ch, xs...)
				}
				field["choices"] = ch
			}
			if _, ok := spec["default"]; ok {
				field["default"] = spec["default"]
			}
			if v, ok := current[key]; ok {
				field["value"] = v
			} else if _, ok := spec["default"]; ok {
				field["value"] = spec["default"]
			} else {
				field["value"] = nil
			}
		}
		fields = append(fields, field)
	}
	return fields
}
