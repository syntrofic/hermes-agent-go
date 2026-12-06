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
