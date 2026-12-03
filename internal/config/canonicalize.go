package config

import (
	"fmt"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func asMap(v any) (*pyval.Map, bool) {
	m, ok := v.(*pyval.Map)
	return m, ok
}

func strOf(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return pyval.Str(v)
}

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case *pyval.Map:
		return len(x.Keys) > 0
	case []any:
		return len(x) > 0
	default:
		return true
	}
}

// Canonicalize is _normalize_root_model_keys (plus max_turns already applied).
func Canonicalize(cfg *pyval.Map) *pyval.Map {
	modelIn, _ := cfg.Get("model")
	modelMap, modelIsMap := asMap(modelIn)
	var modelProvider any
	if modelIsMap {
		modelProvider, _ = modelMap.Get("provider")
	}
	needs := (modelProvider != nil && !isString(modelProvider)) || (modelIsMap && (truthy(modelMap.M["api_base"]) || truthy(modelMap.M["model"]) || truthy(modelMap.M["name"]) ||
		isMap(modelMap.M["default"]) || isMap(modelMap.M["model"]) || isMap(modelMap.M["name"])))
	hasRoot := false
	for _, k := range []string{"provider", "base_url", "context_length", "api_base"} {
		if truthy(cfg.M[k]) {
			hasRoot = true
		}
	}
	if !hasRoot && !needs {
		return cfg
	}
	out := pyval.NewMap()
	for _, k := range cfg.Keys {
		out.Set(k, cfg.M[k])
	}
	var model *pyval.Map
	switch m := out.M["model"].(type) {
	case *pyval.Map:
		model = pyval.NewMap()
		for _, k := range m.Keys {
			model.Set(k, m.M[k])
		}
	default:
		model = pyval.NewMap()
		if m != nil {
			model.Set("default", m)
		}
	}
	out.Set("model", model)

	for _, key := range []string{"default", "model", "name"} {
		val, ok := model.Get(key)
		if !ok {
			continue
		}
		vm, ok := asMap(val)
		if !ok {
			continue
		}
		nestedModel := vm.M["model"]
		if nestedModel == nil {
			nestedModel = vm.M["default"]
		}
		model.Set(key, stringsOf(nestedModel))
		nestedProvider := strings.TrimSpace(strOf(vm.M["provider"]))
		if nestedProvider != "" {
			outer := strings.TrimSpace(strOf(model.M["provider"]))
			if outer == "" || outer == "auto" {
				model.Set("provider", nestedProvider)
			}
		}
	}

	for _, key := range []string{"provider", "base_url", "context_length"} {
		rootVal, ok := out.Get(key)
		if ok && truthy(rootVal) && !truthy(model.M[key]) {
			model.Set(key, rootVal)
		}
		out.Delete(key)
	}

	if model.M["provider"] != nil {
		model.Set("provider", coerceProviderID(model.M["provider"]))
	}
	for _, alias := range []any{out.M["api_base"], model.M["api_base"]} {
		if truthy(alias) && !truthy(model.M["base_url"]) {
			model.Set("base_url", alias)
		}
	}
	out.Delete("api_base")
	model.Delete("api_base")

	alias := model.M["model"]
	if !truthy(alias) {
		alias = model.M["name"]
	}
	if !truthy(model.M["default"]) && truthy(alias) {
		model.Set("default", alias)
	}
	if truthy(model.M["default"]) {
		model.Delete("model")
		model.Delete("name")
	}
	return out
}

func isString(v any) bool { _, ok := v.(string); return ok }
func isMap(v any) bool    { _, ok := v.(*pyval.Map); return ok }

func stringsOf(v any) string {
	if v == nil {
		return ""
	}
	return strings.TrimSpace(strOf(v))
}

func coerceProviderID(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}
