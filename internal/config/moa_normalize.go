package config

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Official hermes_cli/moa_config.py (v0.23.6): normalize_moa_config and helpers.

const DefaultMoaPresetName = "default"

var moaFlatPresetKeys = []string{"reference_models", "aggregator", "reference_temperature", "aggregator_temperature",
	"reference_timeout", "degraded_reference_policy", "fanout", "enabled"}

var validReasoningEfforts = map[string]bool{"minimal": true, "low": true, "medium": true, "high": true, "xhigh": true, "max": true, "ultra": true}

// pyStrOr is Python str(v or "").
func pyStrOr(v any) string {
	if !pyTruthy(v) {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return pyval.Str(v)
}

func moaSlot(provider, model string, enabled bool, withEnabled bool) *pyval.Map {
	m := pyval.NewMap()
	m.Set("provider", provider)
	m.Set("model", model)
	if withEnabled {
		m.Set("enabled", enabled)
	}
	return m
}

func defaultMoaReferenceModels() []any {
	return []any{moaSlot("openai-codex", "gpt-6.1-sol", true, true), moaSlot("openrouter", "deepseek/deepseek-v4-pro", true, true)}
}

func defaultMoaAggregator() *pyval.Map {
	return moaSlot("openrouter", "anthropic/claude-opus-4.8", false, false)
}

// pyFloat is Python float(v); ok=false on TypeError/ValueError.
func pyFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case int64:
		return float64(x), true
	case float64:
		return x, true
	case string:
		s := strings.TrimSpace(x)
		low := strings.ToLower(strings.TrimLeft(s, "+-"))
		switch low {
		case "inf", "infinity":
			if strings.HasPrefix(s, "-") {
				return math.Inf(-1), true
			}
			return math.Inf(1), true
		case "nan":
			return math.NaN(), true
		}
		if strings.Contains(s, "__") || strings.HasPrefix(s, "_") || strings.HasSuffix(s, "_") {
			return 0, false
		}
		f, err := strconv.ParseFloat(strings.ReplaceAll(s, "_", ""), 64)
		if err != nil {
			return 0, false
		}
		return f, true
	}
	return 0, false
}

// pyInt is Python int(v); ok=false on TypeError/ValueError/OverflowError.
func pyInt(v any) (int64, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case int64:
		return x, true
	case float64:
		if math.IsInf(x, 0) || math.IsNaN(x) {
			return 0, false
		}
		return int64(x), true
	case string:
		s := strings.ReplaceAll(strings.TrimSpace(x), "_", "")
		n, err := strconv.ParseInt(s, 10, 64)
		return n, err == nil
	}
	return 0, false
}

// coerceNumber is _coerce_number; isFloat selects the cast.
func coerceNumber(v any, isFloat bool, def any, positive bool) any {
	if v == nil {
		return def
	}
	if s, ok := v.(string); ok && s == "" {
		return def
	}
	if isFloat {
		f, ok := pyFloat(v)
		if !ok || math.IsInf(f, 0) || math.IsNaN(f) || (positive && f <= 0) {
			return def
		}
		return f
	}
	n, ok := pyInt(v)
	if !ok {
		f, fok := pyFloat(v)
		if !fok {
			return def
		}
		n, ok = pyInt(f)
		if !ok {
			return def
		}
	}
	if positive && n <= 0 {
		return def
	}
	return n
}

func coerceFanout(v any) string {
	everyN := func(n int64) string {
		switch {
		case n >= 2:
			return "every_n:" + strconv.FormatInt(n, 10)
		case n == 1:
			return "per_iteration"
		}
		return "user_turn"
	}
	asInt := func(x any) int64 {
		n, _ := coerceNumber(x, false, int64(0), false).(int64)
		return n
	}
	if m, ok := v.(*pyval.Map); ok {
		mode := strings.ToLower(strings.TrimSpace(pyStrOr(m.M["mode"])))
		if mode == "every_n" {
			return everyN(asInt(m.M["n"]))
		}
		v = mode
	}
	mode := strings.ToLower(strings.TrimSpace(pyStrOr(v)))
	if mode == "per_iteration" || mode == "user_turn" {
		return mode
	}
	if strings.HasPrefix(mode, "every_n") {
		_, rest, sep := strings.Cut(mode, ":")
		if !sep {
			return everyN(0)
		}
		return everyN(asInt(strings.TrimSpace(rest)))
	}
	return "user_turn"
}

func coercePrivacyFilter(v any) string {
	switch x := v.(type) {
	case bool:
		if x {
			return "full"
		}
		return ""
	case nil:
		return ""
	}
	mode := strings.ToLower(strings.TrimSpace(pyval.Str(v)))
	if mode == "display" || mode == "full" {
		return mode
	}
	switch mode {
	case "true", "on", "yes", "1":
		return "full"
	}
	return ""
}

// parseReasoningEffort is hermes_constants.parse_reasoning_effort; returns (enabled, effort, ok).
func parseReasoningEffort(v any) (bool, string, bool) {
	if v == nil || v == true {
		return false, "", false
	}
	if m, ok := v.(*pyval.Map); ok {
		if e, has := m.M["enabled"]; has && e == false {
			return false, "", true
		}
		level := strings.TrimSpace(pyStrOr(m.M["effort"]))
		if level == "" {
			return false, "", false
		}
		return true, level, true
	}
	s := strings.ToLower(strings.TrimSpace(pyval.Str(v)))
	switch s {
	case "none", "false", "disabled":
		return false, "", true
	}
	if validReasoningEfforts[s] {
		return true, s, true
	}
	return false, "", false
}

func cleanReasoningEffort(v any) string {
	enabled, effort, ok := parseReasoningEffort(v)
	if !ok {
		return ""
	}
	if !enabled {
		return "none"
	}
	return effort
}

func coerceBool(v any, def bool) bool {
	switch x := v.(type) {
	case nil:
		return def
	case bool:
		return x
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "1", "true", "yes", "on":
			return true
		case "0", "false", "no", "off":
			return false
		}
		return def
	}
	return pyTruthy(v)
}

func moaSlotProblem(slot any) bool {
	m, ok := slot.(*pyval.Map)
	if !ok {
		return true
	}
	provider := strings.TrimSpace(pyStrOr(m.M["provider"]))
	model := strings.TrimSpace(pyStrOr(m.M["model"]))
	return provider == "" || model == "" || strings.ToLower(provider) == "moa"
}

func cleanMoaSlot(slot any, includeEnabled bool) *pyval.Map {
	if moaSlotProblem(slot) {
		return nil
	}
	m := slot.(*pyval.Map)
	clean := pyval.NewMap()
	clean.Set("provider", strings.TrimSpace(pyval.Str(m.M["provider"])))
	clean.Set("model", strings.TrimSpace(pyval.Str(m.M["model"])))
	if e := cleanReasoningEffort(m.M["reasoning_effort"]); e != "" {
		clean.Set("reasoning_effort", e)
	}
	if includeEnabled {
		clean.Set("enabled", coerceBool(m.M["enabled"], true))
	}
	return clean
}

func moaReferenceSlots(raw any) []any {
	if s, ok := raw.(string); ok {
		v, err := pyval.FromJSON([]byte(s))
		if err != nil || !json.Valid([]byte(s)) {
			raw = []any{}
		} else {
			raw = v
		}
	}
	switch x := raw.(type) {
	case []any:
		return x
	case *pyval.Map:
		return []any{x}
	}
	return nil
}

func normalizeMoaPreset(raw any) *pyval.Map {
	m, ok := raw.(*pyval.Map)
	if !ok {
		m = pyval.NewMap()
	}
	var refs []any
	for _, item := range moaReferenceSlots(m.M["reference_models"]) {
		if c := cleanMoaSlot(item, true); c != nil {
			refs = append(refs, c)
		}
	}
	if len(refs) == 0 {
		refs = defaultMoaReferenceModels()
	}
	agg := any(cleanMoaSlot(m.M["aggregator"], false))
	if agg.(*pyval.Map) == nil {
		agg = defaultMoaAggregator()
	}
	policy := strings.ToLower(strings.TrimSpace(pyval.Str(orDefault(m.M["degraded_reference_policy"], "loud"))))
	if policy != "loud" && policy != "silent" {
		policy = "loud"
	}
	var timeout any
	if _, isBool := m.M["reference_timeout"].(bool); !isBool {
		timeout = coerceNumber(m.M["reference_timeout"], true, nil, true)
	}
	out := pyval.NewMap()
	out.Set("enabled", coerceBool(m.M["enabled"], true))
	out.Set("reference_models", refs)
	out.Set("aggregator", agg)
	out.Set("reference_temperature", coerceNumber(m.M["reference_temperature"], true, nil, false))
	out.Set("aggregator_temperature", coerceNumber(m.M["aggregator_temperature"], true, nil, false))
	out.Set("reference_timeout", timeout)
	out.Set("degraded_reference_policy", policy)
	out.Set("fanout", coerceFanout(m.M["fanout"]))
	return out
}

func orDefault(v any, def any) any {
	if pyTruthy(v) {
		return v
	}
	return def
}

// NormalizeMoaConfig is normalize_moa_config.
func NormalizeMoaConfig(raw any) *pyval.Map {
	m, ok := raw.(*pyval.Map)
	if !ok || m == nil {
		m = pyval.NewMap()
	}
	presets := pyval.NewMap()
	if pr, ok := m.M["presets"].(*pyval.Map); ok {
		for _, name := range pr.Keys {
			clean := strings.TrimSpace(name)
			if clean != "" {
				presets.Set(clean, normalizeMoaPreset(pr.M[name]))
			}
		}
	}
	if len(presets.Keys) == 0 {
		presets.Set(DefaultMoaPresetName, normalizeMoaPreset(m))
	}
	def := strings.TrimSpace(pyStrOr(m.M["default_preset"]))
	if _, ok := presets.M[def]; def == "" || !ok {
		def = presets.Keys[0]
	}
	active := strings.TrimSpace(pyStrOr(m.M["active_preset"]))
	if _, ok := presets.M[active]; !ok {
		active = ""
	}
	out := pyval.NewMap()
	out.Set("default_preset", def)
	out.Set("active_preset", active)
	out.Set("presets", presets)
	dp := presets.M[def].(*pyval.Map)
	for _, k := range moaFlatPresetKeys {
		out.Set(k, deepCopy(dp.M[k]))
	}
	out.Set("privacy_filter", coercePrivacyFilter(m.M["privacy_filter"]))
	return out
}
