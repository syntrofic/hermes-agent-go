package curator

import (
	"fmt"
	"math"
	"math/big"
	"sort"
	"strings"
	"unicode/utf16"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// dumpJSON is Python json.dumps(v, indent=indent, sort_keys=sortKeys, ensure_ascii=ascii).
// indent < 0 is the compact form (", " and ": " separators).
func dumpJSON(v any, indent int, sortKeys, ascii bool) string {
	var b strings.Builder
	writeJSON(&b, v, indent, 0, sortKeys, ascii)
	return b.String()
}

func writeJSON(b *strings.Builder, v any, indent, depth int, sortKeys, ascii bool) {
	nl := func(d int) {
		if indent >= 0 {
			b.WriteByte('\n')
			b.WriteString(strings.Repeat(" ", indent*d))
		}
	}
	sep := ", "
	if indent >= 0 {
		sep = ","
	}
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		if x {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case int:
		fmt.Fprintf(b, "%d", x)
	case int64:
		fmt.Fprintf(b, "%d", x)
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
		b.WriteString(jsonStr(x, ascii))
	case []string:
		arr := make([]any, len(x))
		for i, s := range x {
			arr[i] = s
		}
		writeJSON(b, arr, indent, depth, sortKeys, ascii)
	case []any:
		if len(x) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteString(sep)
			}
			nl(depth + 1)
			writeJSON(b, e, indent, depth+1, sortKeys, ascii)
		}
		nl(depth)
		b.WriteByte(']')
	case *pyval.Map:
		if x == nil || len(x.Keys) == 0 {
			b.WriteString("{}")
			return
		}
		keys := append([]string(nil), x.Keys...)
		if sortKeys {
			sort.Strings(keys)
		}
		b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				b.WriteString(sep)
			}
			nl(depth + 1)
			b.WriteString(jsonStr(k, ascii))
			b.WriteString(": ")
			writeJSON(b, x.M[k], indent, depth+1, sortKeys, ascii)
		}
		nl(depth)
		b.WriteByte('}')
	default:
		b.WriteString(jsonStr(fmt.Sprint(v), ascii))
	}
}

func jsonStr(s string, ascii bool) string {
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
			case r < 0x20:
				fmt.Fprintf(&b, `\u%04x`, r)
			case ascii && r > 0x7e:
				if r > 0xffff {
					r1, r2 := utf16.EncodeRune(r)
					fmt.Fprintf(&b, `\u%04x\u%04x`, r1, r2)
				} else {
					fmt.Fprintf(&b, `\u%04x`, r)
				}
			default:
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// m builds an insertion-ordered dict from alternating key/value pairs.
func m(kv ...any) *pyval.Map {
	out := pyval.NewMap()
	for i := 0; i+1 < len(kv); i += 2 {
		out.Set(kv[i].(string), kv[i+1])
	}
	return out
}

func getMap(v any) *pyval.Map {
	x, _ := v.(*pyval.Map)
	return x
}

func mget(mp *pyval.Map, k string) any {
	if mp == nil {
		return nil
	}
	return mp.M[k]
}

func mhas(mp *pyval.Map, k string) bool {
	if mp == nil {
		return false
	}
	_, ok := mp.M[k]
	return ok
}

func copyMap(src *pyval.Map) *pyval.Map {
	out := pyval.NewMap()
	if src != nil {
		for _, k := range src.Keys {
			out.Set(k, src.M[k])
		}
	}
	return out
}

// truthy is Python bool(v).
func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case int:
		return x != 0
	case int64:
		return x != 0
	case *big.Int:
		return x.Sign() != 0
	case float64:
		return x != 0
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case *pyval.Map:
		return x != nil && len(x.Keys) > 0
	}
	return true
}

// strOr is `v or def` for a value expected to be a string.
func strOr(v any, def string) string {
	if !truthy(v) {
		return def
	}
	if s, ok := v.(string); ok {
		return s
	}
	return pyval.Str(v)
}

// pyInt is int(v or 0) with TypeError/ValueError → (0, false).
func pyInt(v any) (int64, bool) {
	switch x := v.(type) {
	case nil:
		return 0, true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case int:
		return int64(x), true
	case int64:
		return x, true
	case *big.Int:
		return x.Int64(), true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return 0, false
		}
		return int64(x), true
	case string:
		if x == "" {
			return 0, true
		}
		s := strings.TrimSpace(strings.ReplaceAll(x, "_", ""))
		n := new(big.Int)
		if _, ok := n.SetString(s, 10); ok {
			return n.Int64(), true
		}
		return 0, false
	}
	return 0, false
}

func intOrZero(v any) int64 {
	n, _ := pyInt(v)
	return n
}

func nonNegInt(v any) int64 {
	if _, ok := v.(bool); ok {
		return 0
	}
	n := intOrZero(v)
	if n < 0 {
		return 0
	}
	return n
}
