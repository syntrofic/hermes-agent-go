package pyval

import (
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// YAML 1.1 implicit resolution for plain scalars, as hermes_yaml's ruamel loaders do
// (version (1, 1)): y/n/yes/no/on/off booleans, ~ / null, 0b/0x/0-octal/sexagesimal ints,
// floats with or without a mantissa dot. yaml.v3 alone resolves YAML 1.2 and would read
// `enabled: off` as the string "off".
var (
	re11Bool  = regexp.MustCompile(`^(?:y|Y|yes|Yes|YES|n|N|no|No|NO|true|True|TRUE|false|False|FALSE|on|On|ON|off|Off|OFF)$`)
	re11Null  = regexp.MustCompile(`^(?:~|null|Null|NULL|)$`)
	re11Int   = regexp.MustCompile(`^(?:[-+]?0b[0-1_]+|[-+]?0[0-7_]+|[-+]?(?:0|[1-9][0-9_]*)|[-+]?0x[0-9a-fA-F_]+|[-+]?[1-9][0-9_]*(?::[0-5]?[0-9])+)$`)
	re11Float = regexp.MustCompile(`^(?:[-+]?(?:[0-9][0-9_]*)\.[0-9_]*(?:[eE][-+]?[0-9]+)?|[-+]?(?:[0-9][0-9_]*)(?:[eE][-+]?[0-9]+)|\.[0-9_]+(?:[eE][-+][0-9]+)?|[-+]?[0-9][0-9_]*(?::[0-5]?[0-9])+\.[0-9_]*|[-+]?\.(?:inf|Inf|INF)|\.(?:nan|NaN|NAN))$`)
)

func isPlainUntagged(n *yaml.Node) bool {
	return n.Style&(yaml.SingleQuotedStyle|yaml.DoubleQuotedStyle|yaml.LiteralStyle|yaml.FoldedStyle|yaml.TaggedStyle) == 0
}

// resolve11 returns the YAML 1.1 value of a plain scalar and whether it is non-string.
func resolve11(s string) (any, bool) {
	switch {
	case re11Null.MatchString(s):
		return nil, true
	case re11Bool.MatchString(s):
		switch s[0] {
		case 'y', 'Y', 't', 'T':
			return true, true
		case 'o', 'O':
			return strings.EqualFold(s, "on"), true
		}
		return false, true
	case re11Int.MatchString(s):
		return parse11Int(s), true
	case re11Float.MatchString(s):
		return parse11Float(s), true
	}
	return nil, false
}

func parse11Int(s string) any {
	t := strings.ReplaceAll(s, "_", "")
	sign := int64(1)
	if strings.HasPrefix(t, "-") {
		sign, t = -1, t[1:]
	} else if strings.HasPrefix(t, "+") {
		t = t[1:]
	}
	var b *big.Int
	switch {
	case strings.Contains(t, ":"):
		b = big.NewInt(0)
		for _, part := range strings.Split(t, ":") {
			d, _ := strconv.ParseInt(part, 10, 64)
			b.Mul(b, big.NewInt(60)).Add(b, big.NewInt(d))
		}
	case strings.HasPrefix(t, "0b"):
		b, _ = new(big.Int).SetString(t[2:], 2)
	case strings.HasPrefix(t, "0x"):
		b, _ = new(big.Int).SetString(t[2:], 16)
	case len(t) > 1 && t[0] == '0':
		b, _ = new(big.Int).SetString(t[1:], 8)
	default:
		b, _ = new(big.Int).SetString(t, 10)
	}
	if b == nil {
		return s
	}
	if sign < 0 {
		b.Neg(b)
	}
	if b.IsInt64() {
		return b.Int64()
	}
	return b
}

func parse11Float(s string) any {
	t := strings.ReplaceAll(s, "_", "")
	low := strings.ToLower(t)
	switch {
	case strings.HasSuffix(low, ".inf"):
		if strings.HasPrefix(low, "-") {
			return math.Inf(-1)
		}
		return math.Inf(1)
	case low == ".nan":
		return math.NaN()
	case strings.Contains(t, ":"):
		sign := 1.0
		if strings.HasPrefix(t, "-") {
			sign, t = -1, t[1:]
		} else if strings.HasPrefix(t, "+") {
			t = t[1:]
		}
		v := 0.0
		for _, part := range strings.Split(t, ":") {
			d, _ := strconv.ParseFloat(part, 64)
			v = v*60 + d
		}
		return sign * v
	}
	f, err := strconv.ParseFloat(t, 64)
	if err != nil {
		return s
	}
	return f
}

// RuamelNumberText is the text ruamel's round-trip emitter writes back for an untouched plain
// scalar s that YAML 1.1 resolves to an int or float (hermes' YAML instance, v0.23.6 quirks
// recorded in testdata/golden/rtwrite): a leading '+' is dropped, sexagesimal becomes decimal,
// a 1.1 octal (0-prefixed) becomes `!!int '0o…'`, a negative hex/binary moves its sign after the
// prefix inside `!!int '…'`, underscore runs collapse, float underscores turn into leading zeros
// (width kept), and .Inf/.NaN spellings are lowercased. ok=false: not a number, leave as is.
func RuamelNumberText(s string) (string, bool) {
	if !re11Int.MatchString(s) {
		if !re11Float.MatchString(s) {
			return "", false
		}
		low := strings.ToLower(s)
		switch {
		case strings.HasSuffix(low, ".inf"):
			if strings.HasPrefix(low, "-") {
				return "-.inf", true
			}
			return ".inf", true
		case low == ".nan":
			return ".nan", true
		case strings.Contains(s, ":"):
			return FloatRepr(parse11Float(s).(float64)), true
		}
		if n := strings.Count(s, "_"); n > 0 {
			sign := ""
			t := s
			if t[0] == '-' || t[0] == '+' {
				sign, t = t[:1], t[1:]
			}
			return sign + strings.Repeat("0", n) + strings.ReplaceAll(t, "_", ""), true
		}
		return s, true
	}
	t := s
	neg := false
	if t[0] == '-' || t[0] == '+' {
		neg, t = t[0] == '-', t[1:]
	}
	switch {
	case strings.Contains(t, ":"):
		return Str(parse11Int(s)), true
	case strings.HasPrefix(t, "0b") || strings.HasPrefix(t, "0x"):
		if neg {
			return "!!int '" + t[:2] + "-" + strings.ReplaceAll(t[2:], "_", "") + "'", true
		}
		return t, true
	case len(t) > 1 && t[0] == '0':
		v := parse11Int(t)
		var oct string
		switch x := v.(type) {
		case int64:
			oct = strconv.FormatInt(x, 8)
		case *big.Int:
			oct = x.Text(8)
		default:
			return s, true
		}
		if neg {
			return "!!int '0o-" + oct + "'", true
		}
		return "!!int '0o" + oct + "'", true
	}
	for strings.Contains(t, "__") {
		t = strings.ReplaceAll(t, "__", "_")
	}
	if strings.Trim(t, "0_") == "" {
		return "0", true
	}
	if neg {
		return "-" + t, true
	}
	return t, true
}
