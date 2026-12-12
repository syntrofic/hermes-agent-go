package server

import (
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/modelpicker"
	"github.com/syntrofic/hermes-agent-go/internal/plugins"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Only literal schema declarations are consumed. Importing a provider or
// invoking a setup hook here would run user Python in the dashboard process.
type memoryField struct {
	key, kind, env string
	fallback       any
	choices        []string
	when           map[string]any
	raw            map[string]any
}

func memoryText(raw any) string {
	if raw == nil {
		return ""
	}
	return pyval.Str(raw)
}

func memoryTitle(s string) string {
	first := true
	return strings.Map(func(r rune) rune {
		if !unicode.IsLetter(r) {
			first = true
			return r
		}
		if first {
			first = false
			return unicode.ToTitle(r)
		}
		return unicode.ToLower(r)
	}, s)
}

func memoryList(raw any) []string {
	entries, _ := raw.([]any)
	out := []string{}
	for _, item := range entries {
		if text := strings.TrimSpace(memoryText(item)); text != "" {
			out = append(out, text)
		}
	}
	return out
}

func normalizeMemoryField(raw map[string]any) memoryField {
	f := memoryField{raw: raw, key: strings.TrimSpace(memoryText(raw["key"])), env: memoryText(raw["env_var"]), fallback: ""}
	if v, ok := raw["default"]; ok {
		f.fallback = v
	}
	f.choices = memoryList(raw["choices"])
	if len(f.choices) == 0 {
		f.choices = memoryList(raw["options"])
	}
	f.when, _ = raw["when"].(map[string]any)
	typ := memoryText(raw["kind"])
	if typ == "" {
		typ = memoryText(raw["type"])
	}
	typ = strings.ToLower(strings.TrimSpace(typ))
	_, boolean := f.fallback.(bool)
	_, integer := f.fallback.(int64)
	_, number := f.fallback.(float64)
	switch {
	case raw["secret"] == true || typ == "secret" || config.IsSecretConfigKey(f.key) || (f.env != "" && config.IsSecretConfigKey(f.env)):
		f.kind = "secret"
	case len(f.choices) > 0:
		f.kind = "select"
	case boolean || typ == "bool" || typ == "boolean":
		f.kind = "boolean"
	case integer || typ == "int" || typ == "integer":
		f.kind = "integer"
	case number || typ == "float" || typ == "number":
		f.kind = "number"
	default:
		f.kind = "text"
	}
	return f
}

func (f memoryField) allowed(s string) bool {
	for _, v := range f.choices {
		if s == v {
			return true
		}
	}
	return false
}

func (f memoryField) coerce(raw any) (any, error) {
	if raw == nil || raw == "" {
		raw = f.fallback
	}
	text := strings.TrimSpace(memoryText(raw))
	switch f.kind {
	case "boolean":
		switch v := raw.(type) {
		case bool:
			return v, nil
		case int64:
			return v != 0, nil
		case float64:
			return v != 0, nil
		}
		switch strings.ToLower(text) {
		case "true", "1", "yes", "on":
			return true, nil
		case "false", "0", "no", "off", "":
			return false, nil
		}
		return nil, fmt.Errorf("Invalid boolean value: %s", text)
	case "integer", "number":
		n, err := strconv.ParseFloat(text, 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || f.kind == "integer" && (math.Trunc(n) != n || n < math.MinInt64 || n >= math.MaxInt64) {
			return nil, fmt.Errorf("Invalid numeric value for '%s'", f.key)
		}
		for _, limit := range []struct{ key, word string }{{"minimum", "least"}, {"maximum", "most"}} {
			rawLimit := f.raw[limit.key]
			if rawLimit == nil {
				continue
			}
			threshold, err := strconv.ParseFloat(memoryText(rawLimit), 64)
			if err == nil && (limit.key == "minimum" && n < threshold || limit.key == "maximum" && n > threshold) {
				return nil, fmt.Errorf("'%s' must be at %s %v", f.key, limit.word, rawLimit)
			}
		}
		if f.kind == "integer" {
			return int64(n), nil
		}
		return n, nil
	case "select":
		if text == "" {
			text = memoryText(f.fallback)
		}
		if !f.allowed(text) {
			return nil, fmt.Errorf("Invalid value for '%s'", f.key)
		}
	}
	if text == "" {
		return f.fallback, nil
	}
	return text, nil
}

type memorySchema struct {
	fields []memoryField
	byKey  map[string]memoryField
	data   map[string]any
	env    map[string]string
}

func readMemorySchema(root string, cfg *pyval.Map, candidate plugins.MemoryCandidate) memorySchema {
	name := candidate.Name
	s := memorySchema{data: map[string]any{}, env: dotenv.ParseFile(filepath.Join(root, ".env")), byKey: map[string]memoryField{}}
	if s.env == nil {
		s.env = map[string]string{}
	}
	merge := func(raw any) {
		if m, ok := raw.(*pyval.Map); ok {
			maps.Copy(s.data, m.M)
		}
	}
	merge(cfgGet(cfg, "memory", "provider_config"))
	// Never reinterpret profile auth or internal registration records as
	// legacy provider settings, even if a plugin has a conflicting name.
	if name != "auth" && name != "credentials" && name != "gateway" && name != "profiles" {
		maps.Copy(s.data, dashboardReadRecord(filepath.Join(root, name+".json")))
		if st, err := os.Lstat(filepath.Join(root, name)); err == nil && st.IsDir() {
			maps.Copy(s.data, dashboardReadRecord(filepath.Join(root, name, "config.json")))
		}
	}
	merge(cfgGet(cfg, "memory", name))
	if name == "holographic" {
		merge(cfgGet(cfg, "plugins", "hermes-memory-store"))
	}
	for _, raw := range candidate.Fields {
		f := normalizeMemoryField(raw)
		if f.key == "" {
			continue
		}
		// Only the serving profile may inherit its launch-time environment.
		// An untrusted plugin cannot publish arbitrary process variables.
		if f.kind == "secret" && f.env != "" && s.env[f.env] == "" && root == home.Dir() {
			s.env[f.env] = os.Getenv(f.env)
		}
		s.fields = append(s.fields, f)
		s.byKey[f.key] = f
	}
	return s
}

func (s memorySchema) fieldValue(f memoryField) (any, bool) {
	v := s.data[f.key]
	if f.kind == "secret" {
		return "", s.env[f.env] != "" || v != nil && v != "" && v != false
	}
	if (v == nil || v == "") && f.env != "" {
		v = s.env[f.env]
	}
	if v == nil || v == "" {
		v = f.fallback
	}
	switch f.kind {
	case "boolean":
		result, err := f.coerce(v)
		if err != nil {
			return false, false
		}
		return result, true
	case "select":
		if !f.allowed(memoryText(v)) {
			v = f.fallback
		}
	}
	value := memoryText(v)
	return value, value != ""
}

func (s memorySchema) visible(f memoryField) bool {
	for key, expected := range f.when {
		dep, ok := s.byKey[key]
		if !ok {
			dep = memoryField{key: key, kind: "text", fallback: ""}
		}
		actual, _ := s.fieldValue(dep)
		if memoryText(actual) != memoryText(expected) {
			return false
		}
	}
	return true
}

func (s memorySchema) configured() bool {
	for _, f := range s.fields {
		if f.raw["required"] == true && s.visible(f) {
			if _, set := s.fieldValue(f); !set {
				return false
			}
		}
	}
	return true
}

func (s memorySchema) publicFields() []map[string]any {
	out := []map[string]any{}
	for _, f := range s.fields {
		label := memoryText(f.raw["label"])
		if label == "" {
			label = memoryTitle(strings.ReplaceAll(f.key, "_", " "))
		}
		value, set := s.fieldValue(f)
		options := []map[string]string{}
		for _, v := range f.choices {
			options = append(options, map[string]string{"value": v, "label": v, "description": ""})
		}
		field := map[string]any{"key": f.key, "kind": f.kind, "label": label, "value": value, "is_set": set, "required": f.raw["required"] == true, "options": options, "when": f.when}
		for _, key := range []string{"description", "placeholder", "url"} {
			field[key] = memoryText(f.raw[key])
		}
		for _, key := range []string{"minimum", "maximum", "step"} {
			field[key] = f.raw[key]
		}
		out = append(out, field)
	}
	return out
}

func (s memorySchema) prepare(values, dest *pyval.Map) ([]endpointSecretChange, error) {
	var changes []endpointSecretChange
	for _, f := range s.fields {
		if !s.visible(f) {
			continue
		}
		v, ok := values.Get(f.key)
		if f.kind == "secret" {
			secret, _ := v.(string)
			secret = strings.TrimSpace(secret)
			if f.env != "" && secret != "" {
				if modelpicker.IsPreview(secret) {
					return nil, fmt.Errorf("%s", modelpicker.RejectedPreview)
				}
				changes = append(changes, endpointSecretChange{key: f.env, value: secret})
			}
			continue
		}
		if !ok {
			v = s.data[f.key]
		}
		next, err := f.coerce(v)
		if err != nil {
			return nil, err
		}
		s.data[f.key] = next
		dest.Set(f.key, next)
	}
	return changes, nil
}
