package argparse

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/dlclark/regexp2"
)

func rlen(s string) int { return utf8.RuneCountInString(s) }

// runeSlice returns s[from:to] counted in runes (Python slicing, clamped).
func runeSlice(s string, from, to int) string {
	r := []rune(s)
	if to > len(r) {
		to = len(r)
	}
	if from > to {
		return ""
	}
	return string(r[from:to])
}

// pyRepr mimics repr() of a Python str.
func pyRepr(s string) string {
	q := byte('\'')
	if strings.Contains(s, "'") && !strings.Contains(s, "\"") {
		q = '"'
	}
	var b strings.Builder
	b.WriteByte(q)
	for _, r := range s {
		switch {
		case r == rune(q) || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, r)
		case !unicode.IsPrint(r) && r > 0x7f:
			if r > 0xffff {
				fmt.Fprintf(&b, `\U%08x`, r)
			} else if r > 0xff {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				fmt.Fprintf(&b, `\x%02x`, r)
			}
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte(q)
	return b.String()
}

// pyStr mimics str() for JSON-decoded values.
func pyStr(v any) string {
	switch x := v.(type) {
	case nil:
		return "None"
	case string:
		return x
	case bool:
		if x {
			return "True"
		}
		return "False"
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10) + ".0"
		}
		return strconv.FormatFloat(x, 'g', -1, 64)
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			if s, ok := e.(string); ok {
				parts[i] = pyRepr(s)
			} else {
				parts[i] = pyStr(e)
			}
		}
		return "[" + strings.Join(parts, ", ") + "]"
	default:
		return fmt.Sprint(v)
	}
}

func isSuppressValue(v any) bool {
	if s, ok := v.(string); ok {
		return s == SuppressStr
	}
	if m, ok := v.(map[string]any); ok {
		return m["__suppress__"] != nil
	}
	return false
}

// ---- textwrap (Python 3.14) ----

const (
	twWS = `[\t\n\x0b\x0c\r ]`
	twWP = `[\w!"'&.,?]`
	twLT = `[^\d\W]`
	twNW = `[^\t\n\x0b\x0c\r ]`
)

var wordsepRe = regexp2.MustCompile(
	`(`+twWS+`+|(?<=`+twWP+`)-{2,}(?=\w)|`+twNW+`+?(?:-(?:(?<=`+twLT+`{2}-)|(?<=`+twLT+`-`+twLT+`-))(?=`+twLT+`-?`+twLT+`)|(?=`+twWS+`|\z)|(?<=`+twWP+`)(?=-{2,}\w)))`,
	regexp2.None)

func twSplit(text string) []string {
	var chunks []string
	runes := []rune(text)
	pos := 0 // rune index
	m, _ := wordsepRe.FindRunesMatch(runes)
	for m != nil {
		if m.Index > pos {
			chunks = append(chunks, string(runes[pos:m.Index]))
		}
		if m.Length > 0 {
			chunks = append(chunks, string(runes[m.Index:m.Index+m.Length]))
		}
		pos = m.Index + m.Length
		m, _ = wordsepRe.FindNextMatch(m)
	}
	if pos < len(runes) {
		chunks = append(chunks, string(runes[pos:]))
	}
	out := chunks[:0]
	for _, c := range chunks {
		if c != "" {
			out = append(out, c)
		}
	}
	return out
}

func isBlank(s string) bool { return strings.Trim(s, "\t\n\x0b\x0c\r ") == "" }

// textwrapWrap mimics textwrap.wrap(text, width, initial_indent=..., subsequent_indent=...)
// with default options (break_long_words, break_on_hyphens, drop_whitespace).
func textwrapWrap(text string, width int, initialIndent, subsequentIndent string) []string {
	// munge whitespace: expandtabs(8) then map whitespace to ' '
	text = expandTabs(text, 8)
	text = strings.Map(func(r rune) rune {
		switch r {
		case '\t', '\n', '\x0b', '\x0c', '\r':
			return ' '
		}
		return r
	}, text)
	chunks := twSplit(text)
	var lines []string
	if width <= 0 {
		panic("invalid width")
	}
	// reverse
	for i, j := 0, len(chunks)-1; i < j; i, j = i+1, j-1 {
		chunks[i], chunks[j] = chunks[j], chunks[i]
	}
	for len(chunks) > 0 {
		var curLine []string
		curLen := 0
		indent := initialIndent
		if len(lines) > 0 {
			indent = subsequentIndent
		}
		w := width - rlen(indent)
		if isBlank(chunks[len(chunks)-1]) && len(lines) > 0 {
			chunks = chunks[:len(chunks)-1]
		}
		for len(chunks) > 0 {
			l := rlen(chunks[len(chunks)-1])
			if curLen+l <= w {
				curLine = append(curLine, chunks[len(chunks)-1])
				chunks = chunks[:len(chunks)-1]
				curLen += l
			} else {
				break
			}
		}
		if len(chunks) > 0 && rlen(chunks[len(chunks)-1]) > w {
			// handle long word
			spaceLeft := w - curLen
			if w < 1 {
				spaceLeft = 1
			}
			if spaceLeft > 0 {
				end := spaceLeft
				chunk := chunks[len(chunks)-1]
				rc := []rune(chunk)
				if len(rc) > spaceLeft {
					// rfind('-', 0, space_left)
					hyphen := -1
					for k := spaceLeft - 1; k >= 0; k-- {
						if rc[k] == '-' {
							hyphen = k
							break
						}
					}
					if hyphen > 0 {
						anyNon := false
						for _, c := range rc[:hyphen] {
							if c != '-' {
								anyNon = true
								break
							}
						}
						if anyNon {
							end = hyphen + 1
						}
					}
				}
				curLine = append(curLine, string(rc[:end]))
				chunks[len(chunks)-1] = string(rc[end:])
			} else if len(curLine) == 0 {
				curLine = append(curLine, chunks[len(chunks)-1])
				chunks = chunks[:len(chunks)-1]
			}
			curLen = 0
			for _, c := range curLine {
				curLen += rlen(c)
			}
		}
		if len(curLine) > 0 && isBlank(curLine[len(curLine)-1]) {
			curLen -= rlen(curLine[len(curLine)-1])
			curLine = curLine[:len(curLine)-1]
		}
		if len(curLine) > 0 {
			lines = append(lines, indent+strings.Join(curLine, ""))
		}
	}
	return lines
}

func textwrapFill(text string, width int, initialIndent, subsequentIndent string) string {
	return strings.Join(textwrapWrap(text, width, initialIndent, subsequentIndent), "\n")
}

func expandTabs(s string, tabsize int) string {
	if !strings.Contains(s, "\t") {
		return s
	}
	var b strings.Builder
	col := 0
	for _, r := range s {
		switch r {
		case '\t':
			n := tabsize - col%tabsize
			b.WriteString(strings.Repeat(" ", n))
			col += n
		case '\n', '\r':
			b.WriteRune(r)
			col = 0
		default:
			b.WriteRune(r)
			col++
		}
	}
	return b.String()
}

// collapseWS is re.sub(r'\s+', ' ', text) with re.ASCII semantics.
func collapseWS(text string) string {
	var b strings.Builder
	inWS := false
	for _, r := range text {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\x0b' || r == '\x0c' {
			if !inWS {
				b.WriteByte(' ')
				inWS = true
			}
			continue
		}
		inWS = false
		b.WriteRune(r)
	}
	return b.String()
}

// pyStrip strips ASCII/Unicode whitespace like str.strip().
func pyStrip(s string) string { return strings.TrimFunc(s, unicode.IsSpace) }
