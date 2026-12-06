package pyval

import (
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// YAMLDump renders v like hermes_yaml's safe dump (ruamel, mapping indent 2,
// sequence indent 4 / dash offset 2, block style, no sorting), without the
// trailing newline Python callers strip with rstrip().
func YAMLDump(v any) string {
	var lines []string
	emitValue(&lines, v, 0, false)
	return strings.Join(lines, "\n")
}

func isCollection(v any) bool {
	switch x := v.(type) {
	case *Map:
		return len(x.Keys) > 0
	case []any:
		return len(x) > 0
	}
	return false
}

// DQString is a string the round-trip writer force-double-quotes (utils.files._rt_value for
// YAML 1.1-ambiguous words such as "off").
type DQString string

// RTNull and RTFloat are None and float as ruamel's round-trip emitter writes them: an empty
// value ("key:") and repr() floats ("1e-07"), where the safe dumper writes "null" / "1.0e-07".
type (
	RTNull  struct{}
	RTFloat float64
)

func scalarText(v any) string {
	switch x := v.(type) {
	case DQString:
		return doubleQuote(string(x))
	case RTNull:
		return ""
	case RTFloat:
		f := float64(x)
		switch {
		case math.IsInf(f, 1):
			return ".inf"
		case math.IsInf(f, -1):
			return "-.inf"
		case math.IsNaN(f):
			return ".nan"
		}
		return FloatRepr(f)
	case nil:
		return "null"
	case bool:
		if x {
			return "true"
		}
		return "false"
	case int64, *big.Int:
		return Str(x)
	case float64:
		return yamlFloat(x)
	case string:
		return yamlString(x)
	case *Map:
		return "{}"
	case []any:
		return "[]"
	}
	return fmt.Sprint(v)
}

func yamlFloat(f float64) string {
	s := FloatRepr(f)
	switch s {
	case "inf":
		return ".inf"
	case "-inf":
		return "-.inf"
	case "nan":
		return ".nan"
	}
	if strings.Contains(s, "e") && !strings.Contains(s, ".") {
		s = strings.Replace(s, "e", ".0e", 1)
	}
	return s
}

func emitValue(lines *[]string, v any, indent int, inSeqItem bool) {
	pad := strings.Repeat(" ", indent)
	switch x := v.(type) {
	case *Map:
		if len(x.Keys) == 0 {
			*lines = append(*lines, pad+"{}")
			return
		}
		for _, k := range x.Keys {
			emitEntry(lines, pad+yamlKey(k)+":", x.M[k], indent)
		}
	case []any:
		if len(x) == 0 {
			*lines = append(*lines, pad+"[]")
			return
		}
		// top-level list: dash at indent+2
		emitSeq(lines, x, indent+2)
	default:
		*lines = append(*lines, pad+scalarText(v))
	}
}

// emitEntry writes "key:" plus its value; childIndent is the column of the key.
func emitEntry(lines *[]string, head string, v any, keyCol int) {
	switch x := v.(type) {
	case *Map:
		if len(x.Keys) == 0 {
			*lines = append(*lines, head+" {}")
			return
		}
		*lines = append(*lines, head)
		for _, k := range x.Keys {
			emitEntry(lines, strings.Repeat(" ", keyCol+2)+yamlKey(k)+":", x.M[k], keyCol+2)
		}
	case []any:
		if len(x) == 0 {
			*lines = append(*lines, head+" []")
			return
		}
		*lines = append(*lines, head)
		emitSeq(lines, x, keyCol+2)
	default:
		*lines = append(*lines, joinScalar(head, scalarText(v)))
	}
}

func emitSeq(lines *[]string, items []any, dashCol int) {
	pad := strings.Repeat(" ", dashCol)
	for _, it := range items {
		switch x := it.(type) {
		case *Map:
			if len(x.Keys) == 0 {
				*lines = append(*lines, pad+"- {}")
				continue
			}
			for i, k := range x.Keys {
				prefix := pad + "  "
				if i == 0 {
					prefix = pad + "- "
				}
				emitEntryAt(lines, prefix+yamlKey(k)+":", x.M[k], dashCol+2)
			}
		case []any:
			if len(x) == 0 {
				*lines = append(*lines, pad+"- []")
				continue
			}
			// nested sequence in sequence: ruamel (sequence=4, offset=2) writes "-   - a"
			sub := []string{}
			emitSeq(&sub, x, dashCol+4)
			for i, l := range sub {
				if i == 0 {
					*lines = append(*lines, pad+"-   "+strings.TrimLeft(l, " "))
				} else {
					*lines = append(*lines, l)
				}
			}
		default:
			*lines = append(*lines, joinScalar(pad+"-", scalarText(it)))
		}
	}
}

// emitEntryAt: like emitEntry but head already carries its leading padding and keyCol is the key column.
func emitEntryAt(lines *[]string, head string, v any, keyCol int) {
	switch x := v.(type) {
	case *Map:
		if len(x.Keys) == 0 {
			*lines = append(*lines, head+" {}")
			return
		}
		*lines = append(*lines, head)
		for _, k := range x.Keys {
			emitEntry(lines, strings.Repeat(" ", keyCol+2)+yamlKey(k)+":", x.M[k], keyCol+2)
		}
	case []any:
		if len(x) == 0 {
			*lines = append(*lines, head+" []")
			return
		}
		*lines = append(*lines, head)
		emitSeq(lines, x, keyCol+2)
	default:
		*lines = append(*lines, joinScalar(head, scalarText(v)))
	}
}

func joinScalar(head, t string) string {
	if t == "" {
		return head
	}
	return head + " " + t
}

func yamlKey(k string) string { return yamlString(k) }

var (
	reInt          = regexp.MustCompile(`^[-+]?(0|[1-9][0-9_]*)$`)
	reFloat        = regexp.MustCompile(`^[-+]?(\.[0-9]+|[0-9][0-9_]*(\.[0-9_]*)?)([eE][-+]?[0-9]+)?$`)
	reSpecialStart = regexp.MustCompile("^[-?:,\\[\\]{}#&*!|>'\"%@`]")
)

func resolvesNonString(s string) bool {
	switch strings.ToLower(s) {
	case "", "~", "null", "true", "false", "yes", "no", "on", "off", "y", "n", ".inf", "-.inf", "+.inf", ".nan":
		return true
	}
	if reInt.MatchString(s) || reFloat.MatchString(s) {
		return true
	}
	if _, err := strconv.ParseInt(strings.ReplaceAll(s, "_", ""), 0, 64); err == nil {
		return true
	}
	// date / timestamp
	if regexp.MustCompile(`^\d{4}-\d{2}-\d{2}([Tt ].*)?$`).MatchString(s) {
		return true
	}
	return false
}

func yamlString(s string) string {
	if needsDoubleQuote(s) {
		return doubleQuote(s)
	}
	if s == "" || resolvesNonString(s) || plainUnsafe(s) {
		return "'" + strings.ReplaceAll(s, "'", "''") + "'"
	}
	return s
}

func needsDoubleQuote(s string) bool {
	for _, r := range s {
		if r == '\n' || r == '\t' || r == '\r' || (r < 0x20) || r == 0x7f || r == 0x85 || r == 0x2028 || r == 0x2029 || r == 0xfeff {
			return true
		}
		if !unicode.IsPrint(r) && r != ' ' {
			return true
		}
	}
	return false
}

func doubleQuote(s string) string {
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
		case '\t':
			b.WriteString(`\t`)
		case '\r':
			b.WriteString(`\r`)
		case 0:
			b.WriteString(`\0`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\x%02X`, r)
			} else if r == 0x85 {
				b.WriteString(`\N`)
			} else if r == 0x2028 {
				b.WriteString(`\L`)
			} else if r == 0x2029 {
				b.WriteString(`\P`)
			} else if r == 0xfeff {
				b.WriteString(`\uFEFF`)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func plainUnsafe(s string) bool {
	if strings.HasPrefix(s, " ") || strings.HasSuffix(s, " ") {
		return true
	}
	if reSpecialStart.MatchString(s) {
		// '-' / '?' / ':' are fine when followed by a non-space char
		if (s[0] == '-' || s[0] == '?' || s[0] == ':') && len(s) > 1 && s[1] != ' ' {
			// plain allowed
		} else {
			return true
		}
	}
	if strings.Contains(s, ": ") || strings.Contains(s, " #") || strings.HasSuffix(s, ":") {
		return true
	}
	if s == "---" || s == "..." || strings.HasPrefix(s, "--- ") || strings.HasPrefix(s, "... ") {
		return true
	}
	return false
}
