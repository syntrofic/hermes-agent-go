package pets

import (
	"fmt"
	"math"
	"math/big"
	"strings"
	"unicode/utf16"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// dumpsIndent2 is json.dumps(v, indent=2) (ensure_ascii=True, separators (",", ": ")).
func dumpsIndent2(v any) string {
	var b strings.Builder
	dumpValue(&b, v, 0)
	return b.String()
}

func dumpValue(b *strings.Builder, v any, level int) {
	pad := func(l int) string { return "\n" + strings.Repeat("  ", l) }
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		if x {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case int64:
		fmt.Fprint(b, x)
	case *big.Int:
		b.WriteString(x.String())
	case float64:
		switch {
		case math.IsInf(x, 1):
			b.WriteString("Infinity")
		case math.IsInf(x, -1):
			b.WriteString("-Infinity")
		case math.IsNaN(x):
			b.WriteString("NaN")
		default:
			b.WriteString(pyval.FloatRepr(x))
		}
	case string:
		b.WriteString(asciiJSONString(x))
	case []any:
		if len(x) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteString("[")
		for i, e := range x {
			if i > 0 {
				b.WriteString(",")
			}
			b.WriteString(pad(level + 1))
			dumpValue(b, e, level+1)
		}
		b.WriteString(pad(level) + "]")
	case *pyval.Map:
		if len(x.Keys) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteString("{")
		for i, k := range x.Keys {
			if i > 0 {
				b.WriteString(",")
			}
			b.WriteString(pad(level+1) + asciiJSONString(k) + ": ")
			dumpValue(b, x.M[k], level+1)
		}
		b.WriteString(pad(level) + "}")
	default:
		b.WriteString(asciiJSONString(fmt.Sprint(v)))
	}
}

func asciiJSONString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			switch {
			case r < 0x20 || (r >= 0x7f && r < 0x10000):
				if r < 0x7f {
					fmt.Fprintf(&b, `\u%04x`, r)
				} else {
					fmt.Fprintf(&b, `\u%04x`, r)
				}
			case r >= 0x10000:
				r1, r2 := utf16.EncodeRune(r)
				fmt.Fprintf(&b, `\u%04x\u%04x`, r1, r2)
			default:
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// pyFalsy is Python truthiness negated for decoded JSON values.
func pyFalsy(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case bool:
		return !x
	case int64:
		return x == 0
	case *big.Int:
		return x.Sign() == 0
	case float64:
		return x == 0
	case string:
		return x == ""
	case []any:
		return len(x) == 0
	case *pyval.Map:
		return len(x.Keys) == 0
	}
	return false
}

// strOr is Python str(v or d).
func strOr(v any, d string) string {
	if pyFalsy(v) {
		return d
	}
	return pyval.Str(v)
}

// pyJSONLoads decodes like json.loads for the inputs pets meet; errors carry Python's
// "Expecting value: line L column C (char P)" wording when the document does not start with a value.
func pyJSONLoads(data []byte) (any, error) {
	v, err := pyval.FromJSON(data)
	if err == nil {
		return v, nil
	}
	s := string(data)
	i := 0
	for i < len(s) && strings.ContainsRune(" \t\n\r", rune(s[i])) {
		i++
	}
	if i == len(s) || !strings.ContainsRune(`{["-0123456789tfnNI`, rune(s[i])) {
		line := strings.Count(s[:i], "\n") + 1
		col := i - strings.LastIndex(s[:i], "\n")
		return nil, fmt.Errorf("Expecting value: line %d column %d (char %d)", line, col, len([]rune(s[:i])))
	}
	return nil, err
}
