package pyval

import (
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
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
		*lines = append(*lines, foldScalar(head, v, keyCol+2)...)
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
			*lines = append(*lines, foldScalar(pad+"-", it, dashCol+2)...)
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
		*lines = append(*lines, foldScalar(head, v, keyCol+2)...)
	}
}

func joinScalar(head, t string) string {
	if t == "" {
		return head
	}
	return head + " " + t
}

// yamlBestWidth is ruamel's emitter best_width (hermes_yaml.safe_dump width=80).
const yamlBestWidth = 80

// foldScalar writes "head value", folding long plain and single-quoted strings the way
// ruamel's Emitter.write_plain / write_single_quoted do; indent is the continuation column.
func foldScalar(head string, v any, indent int) []string {
	s, ok := v.(string)
	if !ok {
		return []string{joinScalar(head, scalarText(v))}
	}
	t := yamlString(s)
	if t == s && s != "" {
		return foldPlain(head, s, indent)
	}
	if strings.HasPrefix(t, "'") {
		return foldSingle(head, s, indent)
	}
	w := &yamlLineWriter{indent: indent}
	w.write(head + " ")
	writeDoubleQuoted(w, []rune(s), true)
	return w.done()
}

type yamlLineWriter struct {
	lines  []string
	cur    strings.Builder
	column int
	indent int
}

func (w *yamlLineWriter) write(s string) {
	w.cur.WriteString(s)
	w.column += len([]rune(s))
}

func (w *yamlLineWriter) writeIndent() {
	w.lines = append(w.lines, w.cur.String())
	w.cur.Reset()
	w.cur.WriteString(strings.Repeat(" ", w.indent))
	w.column = w.indent
}

func (w *yamlLineWriter) done() []string { return append(w.lines, w.cur.String()) }

func foldPlain(head, s string, indent int) []string {
	w := &yamlLineWriter{indent: indent}
	w.write(head + " ")
	text := []rune(s)
	spaces := false
	start := 0
	for end := 0; end <= len(text); end++ {
		var ch rune = -1
		if end < len(text) {
			ch = text[end]
		}
		if spaces {
			if ch != ' ' {
				if start+1 == end && w.column >= yamlBestWidth {
					w.writeIndent()
				} else {
					w.write(string(text[start:end]))
				}
				start = end
			}
		} else if ch == -1 || ch == ' ' {
			data := string(text[start:end])
			if len(text[start:end])+w.column > yamlBestWidth && w.column > w.indent {
				w.writeIndent()
			}
			w.write(data)
			start = end
		}
		if ch != -1 {
			spaces = ch == ' '
		}
	}
	return w.done()
}

func isYAMLBreak(r rune) bool { return r == '\n' || r == 0x85 || r == 0x2028 || r == 0x2029 }

func foldSingle(head, s string, indent int) []string {
	w := &yamlLineWriter{indent: indent}
	w.write(head + " '")
	text := []rune(s)
	spaces, breaks := false, false
	start := 0
	for end := 0; end <= len(text); end++ {
		var ch rune = -1
		if end < len(text) {
			ch = text[end]
		}
		if spaces {
			if ch != ' ' {
				if start+1 == end && w.column > yamlBestWidth && start != 0 && end != len(text) {
					w.writeIndent()
				} else {
					w.write(string(text[start:end]))
				}
				start = end
			}
		} else if breaks {
			if ch == -1 || !isYAMLBreak(ch) {
				if text[start] == '\n' {
					w.writeIndent()
				}
				for _, br := range text[start:end] {
					if br == '\n' {
						w.writeIndent()
					} else {
						w.cur.WriteRune(br)
						w.column = 0
					}
				}
				w.padToIndent()
				start = end
			}
		} else if ch == -1 || ch == ' ' || isYAMLBreak(ch) || ch == '\'' {
			if start < end {
				w.write(string(text[start:end]))
				start = end
			}
		}
		if ch == '\'' {
			w.write("''")
			start = end + 1
		}
		if ch != -1 {
			spaces = ch == ' '
			breaks = isYAMLBreak(ch)
		}
	}
	w.write("'")
	return w.done()
}

// padToIndent is the space run ruamel write_indent adds after an explicit line-break char.
func (w *yamlLineWriter) padToIndent() {
	if w.column < w.indent {
		w.cur.WriteString(strings.Repeat(" ", w.indent-w.column))
		w.column = w.indent
	}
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
	plainOK := s != "" && !resolvesNonString(s) && !plainUnsafe(s)
	special, single := yamlScalarAnalysis(s)
	if plainOK && !special && single == yamlPlain {
		return s
	}
	// ruamel choose_scalar_style: a quoted scalar holding ' or \n is always double-quoted.
	if special || single == yamlDoubleOnly || strings.ContainsAny(s, "'\n") {
		return doubleQuote(s)
	}
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

const (
	yamlPlain = iota
	yamlSingleOK
	yamlDoubleOnly
)

// yamlScalarAnalysis is the slice of ruamel Emitter.analyze_scalar (allow_unicode=True) that
// decides between plain, single-quoted and double-quoted: special characters, line breaks and
// the space/break combinations.
func yamlScalarAnalysis(s string) (special bool, style int) {
	rs := []rune(s)
	style = yamlPlain
	prevSpace, prevBreak := false, false
	for _, ch := range rs {
		if ch != '\n' && !(ch >= 0x20 && ch <= 0x7e) {
			if !((ch == 0x85 || (ch >= 0xa0 && ch <= 0xd7ff) || (ch >= 0xe000 && ch <= 0xfffd) ||
				(ch >= 0x10000 && ch <= 0x10ffff)) && ch != 0xfeff) {
				special = true
			}
		}
		switch {
		case ch == ' ':
			if prevBreak {
				style = yamlDoubleOnly
			}
			prevSpace, prevBreak = true, false
		case isYAMLBreak(ch):
			if prevSpace {
				style = yamlDoubleOnly
			}
			if style == yamlPlain {
				style = yamlSingleOK
			}
			prevSpace, prevBreak = false, true
		default:
			prevSpace, prevBreak = false, false
		}
	}
	return special, style
}

func needsDoubleQuote(s string) bool {
	special, style := yamlScalarAnalysis(s)
	return special || style == yamlDoubleOnly || strings.Contains(s, "\n")
}

func doubleQuote(s string) string {
	w := &yamlLineWriter{}
	writeDoubleQuoted(w, []rune(s), false)
	return w.cur.String()
}

// yamlEscapes is ruamel Emitter.ESCAPE_REPLACEMENTS.
var yamlEscapes = map[rune]string{0: "0", 7: "a", 8: "b", 9: "t", 10: "n", 11: "v", 12: "f", 13: "r", 0x1b: "e",
	'"': "\"", '\\': "\\", 0x85: "N", 0xa0: "_", 0x2028: "L", 0x2029: "P"}

func yamlDQEscaped(ch rune) bool {
	switch ch {
	case '"', '\\', 0x85, 0x2028, 0x2029, 0xfeff:
		return true
	}
	printable := (ch >= 0x20 && ch <= 0x7e) || (ch >= 0xa0 && ch <= 0xd7ff) || (ch >= 0xe000 && ch <= 0xfffd) ||
		(ch >= 0x10000 && ch <= 0x10ffff)
	return !printable
}

// writeDoubleQuoted is ruamel Emitter.write_double_quoted (allow_unicode=True, best_width 80);
// split=false never folds.
func writeDoubleQuoted(w *yamlLineWriter, text []rune, split bool) {
	w.write("\"")
	n := len(text)
	start, end := 0, 0
	for end <= n {
		var ch rune = -1
		if end < n {
			ch = text[end]
		}
		if ch == -1 || yamlDQEscaped(ch) {
			if start < end {
				w.write(string(text[start:end]))
				start = end
			}
			if ch != -1 {
				var data string
				if r, ok := yamlEscapes[ch]; ok {
					data = "\\" + r
				} else if ch <= 0xff {
					data = fmt.Sprintf("\\x%02X", ch)
				} else if ch <= 0xffff {
					data = fmt.Sprintf("\\u%04X", ch)
				} else {
					data = fmt.Sprintf("\\U%08X", ch)
				}
				w.write(data)
				start = end + 1
			}
		}
		if split && 0 < end && end < n-1 && (ch == ' ' || start >= end) && w.column+(end-start) > yamlBestWidth {
			needBackslash := true
			if n > end {
				if sp := runeIndex(text, ' ', end, n); sp >= 0 {
					if nl := runeIndex(text, '\n', end, sp); nl >= 0 {
						sp = nl
					}
					if sp+1 < n && !(text[sp] == '\n' && text[sp+1] != ' ') && !runeIn(text[end:sp], '"') &&
						!runeIn(text[end:sp], '\'') && text[sp+1] != ' ' && text[sp+1] != '\n' &&
						!(text[end-1] == ' ' && text[end] == ' ') && start != end {
						needBackslash = false
					}
				}
			}
			data := ""
			if start < end {
				data = string(text[start:end])
			}
			if needBackslash {
				data += "\\"
			}
			if start < end {
				start = end
			}
			w.write(data)
			w.writeIndent()
			if text[start] == ' ' {
				if !needBackslash {
					start++
				} else {
					w.write("\\")
				}
			}
		}
		end++
	}
	w.write("\"")
}

func runeIndex(text []rune, r rune, from, to int) int {
	for i := from; i < to && i < len(text); i++ {
		if text[i] == r {
			return i
		}
	}
	return -1
}

func runeIn(text []rune, r rune) bool { return runeIndex(text, r, 0, len(text)) >= 0 }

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
