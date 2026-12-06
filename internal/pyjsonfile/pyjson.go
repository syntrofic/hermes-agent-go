package pyjsonfile

import (
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// DumpIndent2 is json.dumps(v, indent=2, ensure_ascii=False) for pyval values.
func DumpIndent2(v any) string {
	var b strings.Builder
	writeIndent(&b, v, 0)
	return b.String()
}

func writeIndent(b *strings.Builder, v any, depth int) {
	pad := func(d int) string { return strings.Repeat("  ", d) }
	switch x := v.(type) {
	case *pyval.Map:
		if len(x.Keys) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteString("{\n")
		for i, k := range x.Keys {
			if i > 0 {
				b.WriteString(",\n")
			}
			b.WriteString(pad(depth + 1))
			b.WriteString(pyval.JSONDumps(k))
			b.WriteString(": ")
			writeIndent(b, x.M[k], depth+1)
		}
		b.WriteString("\n" + pad(depth) + "}")
	case []any:
		if len(x) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteString("[\n")
		for i, e := range x {
			if i > 0 {
				b.WriteString(",\n")
			}
			b.WriteString(pad(depth + 1))
			writeIndent(b, e, depth+1)
		}
		b.WriteString("\n" + pad(depth) + "]")
	default:
		b.WriteString(pyval.JSONDumps(v))
	}
}

// PyEqual is Python == over decoded JSON values (dict equality ignores key order).
func PyEqual(a, b any) bool {
	switch x := a.(type) {
	case *pyval.Map:
		y, ok := b.(*pyval.Map)
		if !ok || len(x.M) != len(y.M) {
			return false
		}
		for k, v := range x.M {
			w, ok := y.M[k]
			if !ok || !PyEqual(v, w) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !PyEqual(x[i], y[i]) {
				return false
			}
		}
		return true
	}
	if fa, ok := Num(a); ok {
		if fb, ok2 := Num(b); ok2 {
			return fa == fb
		}
	}
	return pyval.JSONDumps(a) == pyval.JSONDumps(b) && sameKind(a, b)
}

func sameKind(a, b any) bool {
	switch a.(type) {
	case string:
		_, ok := b.(string)
		return ok
	case bool:
		_, ok := b.(bool)
		return ok
	case nil:
		return b == nil
	}
	return true
}

// Num returns the numeric value of an int/float JSON scalar (bool excluded, as JSON keeps them apart).
func Num(v any) (float64, bool) {
	switch x := v.(type) {
	case int64:
		return float64(x), true
	case float64:
		return x, true
	}
	return 0, false
}
