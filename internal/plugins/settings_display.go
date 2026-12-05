package plugins

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Official humanizeSettingKey acronyms (plugins_settings/cli.py).
var keyAcronyms = map[string]struct{}{
	"ai": {}, "api": {}, "cpu": {}, "css": {}, "dns": {}, "gpu": {}, "html": {},
	"http": {}, "https": {}, "id": {}, "ip": {}, "json": {}, "llm": {}, "mcp": {},
	"oauth": {}, "sql": {}, "ssh": {}, "ssl": {}, "tls": {}, "tts": {}, "ui": {},
	"uri": {}, "url": {}, "xml": {},
}

var acronymSpelling = map[string]string{
	"ids": "IDs", "oauth": "OAuth", "urls": "URLs",
}

var (
	camelBoundary1 = regexp.MustCompile(`([a-z0-9])([A-Z])`)
	camelBoundary2 = regexp.MustCompile(`([A-Z]+)([A-Z][a-z])`)
	keySplitRE     = regexp.MustCompile(`[\s_.\-/]+`)
)

// HumanizeKey is official humanize_key: maps_api_key → "Maps API key".
func HumanizeKey(key string) string {
	spaced := camelBoundary1.ReplaceAllString(key, `${1} ${2}`)
	spaced = camelBoundary2.ReplaceAllString(spaced, `${1} ${2}`)
	parts := keySplitRE.Split(spaced, -1)
	var words []string
	for _, w := range parts {
		if w != "" {
			words = append(words, w)
		}
	}
	out := make([]string, 0, len(words))
	for i, word := range words {
		lower := strings.ToLower(word)
		if sp, ok := acronymSpelling[lower]; ok {
			out = append(out, sp)
			continue
		}
		if _, ok := keyAcronyms[lower]; ok {
			out = append(out, strings.ToUpper(lower))
			continue
		}
		if i == 0 {
			if lower == "" {
				out = append(out, lower)
			} else {
				out = append(out, strings.ToUpper(lower[:1])+lower[1:])
			}
		} else {
			out = append(out, lower)
		}
	}
	return strings.Join(out, " ")
}

// DisplayValue is official display_value: secrets never echoed, only set/not set.
func DisplayValue(field map[string]any) string {
	if masked, _ := field["masked"].(bool); masked {
		if has, _ := field["has_value"].(bool); has {
			return "set"
		}
		return "not set"
	}
	value := field["value"]
	if value == nil || value == "" {
		return "not set"
	}
	switch v := value.(type) {
	case bool:
		if v {
			return "on"
		}
		return "off"
	case []any, map[string]any:
		b, err := json.Marshal(v)
		if err != nil {
			return "not set"
		}
		return string(b)
	default:
		return fmt.Sprint(v)
	}
}

// SettingsFieldRow is official _row typography.
func SettingsFieldRow(field map[string]any) string {
	label, _ := field["label"].(string)
	flag := ""
	if req, _ := field["required"].(bool); req {
		flag = "  (required)"
	}
	return fmt.Sprintf("%s: %s%s", label, DisplayValue(field), flag)
}

// MissingRequiredLabels is official _missing_required: labels of required fields
// with no value (stored secret / env counts via has_value).
func MissingRequiredLabels(fields []map[string]any) []string {
	var out []string
	for _, f := range fields {
		req, _ := f["required"].(bool)
		if !req {
			continue
		}
		masked, _ := f["masked"].(bool)
		typ, _ := f["type"].(string)
		filled := false
		if masked || typ == "env" {
			filled, _ = f["has_value"].(bool)
		} else {
			v := f["value"]
			filled = v != nil && v != ""
		}
		if !filled {
			label, _ := f["label"].(string)
			out = append(out, label)
		}
	}
	return out
}

// ParseJSONSettingValue is official parse_json_value: JSON or YAML that
// round-trips through JSON (lists/mappings of JSON scalars only).
func ParseJSONSettingValue(raw string) (any, error) {
	var value any
	if err := yaml.Unmarshal([]byte(raw), &value); err != nil {
		return nil, fmt.Errorf("that is not valid JSON or YAML (check the brackets and quotes)")
	}
	value = asStringKeyedDeep(value)
	switch value.(type) {
	case []any, map[string]any:
	default:
		return nil, fmt.Errorf("expected a list like [a, b] or a mapping like {key: value}")
	}
	b, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("use only text, numbers, true/false and nested lists or mappings (quote dates and times)")
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("use only text, numbers, true/false and nested lists or mappings (quote dates and times)")
	}
	return asStringKeyedDeep(out), nil
}

func asStringKeyedDeep(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = asStringKeyedDeep(val)
		}
		return out
	case map[any]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			ks, ok := k.(string)
			if !ok {
				continue
			}
			out[ks] = asStringKeyedDeep(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = asStringKeyedDeep(val)
		}
		return out
	default:
		return v
	}
}

// SettingsFieldType is official _field_type: manifest type → wire field type.
func SettingsFieldType(spec map[string]any) string {
	if spec == nil {
		return "string"
	}
	if choices, ok := spec["choices"]; ok && choices != nil {
		return "enum"
	}
	raw, _ := spec["type"].(string)
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "str", "string", "":
		return "string"
	case "int", "integer", "float", "number":
		return "number"
	case "bool", "boolean":
		return "boolean"
	case "list", "array", "dict", "object":
		return "json"
	case "secret":
		return "secret"
	default:
		return "string"
	}
}

// SecretEnvName exports official secret_env_name (show helpers share the same rule).
func SecretEnvName(pluginID, key string, spec map[string]any) string {
	return secretEnvName(pluginID, key, spec)
}
