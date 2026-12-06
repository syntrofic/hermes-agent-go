package skills

import (
	"fmt"
	"math/big"
	"strings"
	"unicode/utf16"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// PyJSONIndent is json.dumps(v, indent=n, ensure_ascii=ensureASCII).
func PyJSONIndent(v any, indent int, ensureASCII bool) string {
	var b strings.Builder
	pyJSON(&b, v, indent, 0, ensureASCII)
	return b.String()
}

// PyJSONCompact is json.dumps(v, ensure_ascii=ensureASCII) (", " / ": " separators).
func PyJSONCompact(v any, ensureASCII bool) string {
	var b strings.Builder
	pyJSON(&b, v, -1, 0, ensureASCII)
	return b.String()
}

func pyJSON(b *strings.Builder, v any, indent, level int, ascii bool) {
	nl := func(l int) {
		if indent >= 0 {
			b.WriteString("\n" + strings.Repeat(" ", indent*l))
		}
	}
	sep := ", "
	if indent >= 0 {
		sep = ","
	}
	switch x := v.(type) {
	case []any:
		if len(x) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteString("[")
		for i, e := range x {
			if i > 0 {
				b.WriteString(sep)
			}
			nl(level + 1)
			pyJSON(b, e, indent, level+1, ascii)
		}
		nl(level)
		b.WriteString("]")
	case []string:
		l := make([]any, len(x))
		for i, s := range x {
			l[i] = s
		}
		pyJSON(b, l, indent, level, ascii)
	case *pyval.Map:
		if len(x.Keys) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteString("{")
		for i, k := range x.Keys {
			if i > 0 {
				b.WriteString(sep)
			}
			nl(level + 1)
			b.WriteString(pyJSONString(k, ascii))
			b.WriteString(": ")
			pyJSON(b, x.M[k], indent, level+1, ascii)
		}
		nl(level)
		b.WriteString("}")
	case string:
		b.WriteString(pyJSONString(x, ascii))
	case int:
		fmt.Fprint(b, x)
	case int64, *big.Int, float64, bool, nil:
		b.WriteString(pyval.JSONDumps(x))
	default:
		b.WriteString(pyJSONString(fmt.Sprint(x), ascii))
	}
}

func pyJSONString(s string, ascii bool) string {
	if !ascii {
		return pyval.JSONDumps(s)
	}
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\b':
			b.WriteString(`\b`)
		case r == '\f':
			b.WriteString(`\f`)
		case r < 0x20 || (r > 0x7e && r <= 0xffff):
			fmt.Fprintf(&b, `\u%04x`, r)
		case r > 0xffff:
			a, c := utf16.EncodeRune(r)
			fmt.Fprintf(&b, `\u%04x\u%04x`, a, c)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
