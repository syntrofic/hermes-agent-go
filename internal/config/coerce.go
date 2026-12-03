package config

import (
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"gopkg.in/yaml.v3"
)

var scalarWords = map[string]any{
	"true": true, "yes": true, "on": true,
	"false": false, "no": false, "off": false,
	"null": nil, "none": nil, "~": nil,
}

func looksStructured(value string) bool {
	stripped := strings.TrimLeft(value, " \t")
	if strings.HasPrefix(stripped, "[") || strings.HasPrefix(stripped, "{") {
		return true
	}
	if !strings.Contains(value, "\n") {
		return false
	}
	for _, line := range strings.Split(value, "\n") {
		item := strings.TrimSpace(line)
		if item == "-" || strings.HasPrefix(item, "- ") {
			return true
		}
		head, rest, ok := strings.Cut(item, ": ")
		if ok && head != "" && !strings.Contains(head, " ") && !strings.HasPrefix(head, "#") {
			_ = rest
			return true
		}
		if strings.HasSuffix(item, ":") {
			h := strings.TrimSuffix(item, ":")
			if h != "" && !strings.Contains(h, " ") {
				return true
			}
		}
	}
	return false
}

func parseIntLikePython(s string) (any, error) {
	s = strings.TrimSpace(s)
	n, ok := new(big.Int).SetString(s, 0)
	if !ok {
		return nil, errNotInt
	}
	if n.IsInt64() {
		return n.Int64(), nil
	}
	return n, nil
}

type notInt struct{}

func (notInt) Error() string { return "not int" }

var errNotInt notInt

func coerceFloat(s string) (float64, bool) {
	// Decimal(value) != Decimal(str(f)) → stay string; NaN/inf rejected.
	f, err := parseFloatExact(s)
	return f, err == nil
}

func parseFloatExact(s string) (float64, error) {
	s = strings.TrimSpace(s)
	var f float64
	if _, err := parseStdFloat(s, &f); err != nil {
		return 0, err
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, errNotInt
	}
	// Compare via pyval-style decimal: str(f) should equal a Decimal-preserving check.
	// Python: Decimal(value) != Decimal(str(f))
	if !decimalEqual(s, pyval.FloatRepr(f)) {
		return 0, errNotInt
	}
	return f, nil
}

func parseStdFloat(s string, f *float64) (bool, error) {
	v, err := strconvParseFloat(s)
	if err != nil {
		return false, err
	}
	*f = v
	return true, nil
}

func strconvParseFloat(s string) (float64, error) {
	// implemented below with strconv
	return parseFloat(s)
}

// quotedBool is _quoted_bool.
func quotedBool(stripped string) (bool, bool) {
	if len(stripped) < 2 {
		return false, false
	}
	q := stripped[0]
	if q != '\'' && q != '"' || stripped[len(stripped)-1] != q {
		return false, false
	}
	inner := strings.ToLower(strings.TrimSpace(stripped[1 : len(stripped)-1]))
	v, ok := scalarWords[inner]
	b, isBool := v.(bool)
	if !ok || !isBool {
		return false, false
	}
	return b, true
}

// CoerceSetValue is _coerce_config_set_value. onInvalid is called (and should not return)
// when a structured literal is invalid YAML.
func CoerceSetValue(key, value string, onInvalid func(msg string)) any {
	def, hasDef := DefaultValueForKey(key)
	if _, isStr := def.(string); isStr && hasDef && !(key == "model" && looksStructured(value)) {
		return value
	}
	stripped := strings.TrimSpace(value)
	lower := strings.ToLower(stripped)
	if v, ok := scalarWords[lower]; ok {
		return v
	}
	if _, isBool := def.(bool); isBool && hasDef {
		if b, ok := quotedBool(stripped); ok {
			return b
		}
	}
	if n, err := parseIntLikePython(stripped); err == nil {
		return n
	}
	if f, err := parseFloatExact(stripped); err == nil {
		return f
	}
	if !looksStructured(value) {
		return value
	}
	var node yaml.Node
	if err := yaml.Unmarshal([]byte(value), &node); err != nil {
		detail := err.Error()
		if i := strings.IndexByte(detail, '\n'); i >= 0 {
			detail = detail[:i]
		}
		onInvalid("✗ Value for '" + key + "' looks like a list/mapping but is not valid YAML/JSON (" + detail + ") — nothing was written.\n  Fix the literal, or quote it (e.g. \"'[text'\") to store a plain string.")
		return value
	}
	parsed, err := pyval.FromYAML([]byte(value))
	if err != nil {
		onInvalid("✗ Value for '" + key + "' looks like a list/mapping but is not valid YAML/JSON (" + err.Error() + ") — nothing was written.\n  Fix the literal, or quote it (e.g. \"'[text'\") to store a plain string.")
		return value
	}
	switch parsed.(type) {
	case *pyval.Map, []any:
		return parsed
	}
	return value
}

func parseFloat(s string) (float64, error) {
	return strconv.ParseFloat(s, 64)
}

func decimalEqual(raw, floatStr string) bool {
	// Approximate Python Decimal(value) == Decimal(str(f)) for ordinary literals.
	a, ok1 := new(big.Rat).SetString(strings.TrimSpace(raw))
	b, ok2 := new(big.Rat).SetString(strings.TrimSpace(floatStr))
	if !ok1 || !ok2 {
		return strings.TrimSpace(raw) == strings.TrimSpace(floatStr)
	}
	return a.Cmp(b) == 0
}
