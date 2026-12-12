// Package dotenv is a port of python-dotenv's parser (interpolate=False) plus
// Hermes's own .env writer (quote, sanitize, 0600, in-place key update).
package dotenv

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	reNewline               = regexp.MustCompile(`(\r\n|\n|\r)`)
	reMultilineWhitespace   = regexp.MustCompile(`(?m)\s*`)
	reWhitespace            = regexp.MustCompile(`[^\S\r\n]*`)
	reExport                = regexp.MustCompile(`(?:export[^\S\r\n]+)?`)
	reSingleQuotedKey       = regexp.MustCompile(`'([^']+)'`)
	reUnquotedKey           = regexp.MustCompile(`([^=#\s]+)`)
	reEqualSign             = regexp.MustCompile(`(=[^\S\r\n]*)`)
	reSingleQuotedValue     = regexp.MustCompile(`(?s)'((?:\\.|[^'\\])*)'`)
	reDoubleQuotedValue     = regexp.MustCompile(`(?s)"((?:\\.|[^"\\])*)"`)
	reUnquotedValue         = regexp.MustCompile(`([^\r\n]*)`)
	reComment               = regexp.MustCompile(`(?:[^\S\r\n]*#[^\r\n]*)?`)
	reEndOfLine             = regexp.MustCompile(`[^\S\r\n]*(?:\r\n|\n|\r|$)`)
	reRestOfLine            = regexp.MustCompile(`[^\r\n]*(?:\r|\n|\r\n)?`)
	reDoubleQuoteEscapes    = regexp.MustCompile(`\\[\\'"abfnrtv]`)
	reSingleQuoteEscapes    = regexp.MustCompile(`\\[\\']`)
	reUnquotedInlineComment = regexp.MustCompile(`\s+#.*`)
)

type parseErr struct{}

func (parseErr) Error() string { return "dotenv parse" }

type reader struct {
	s                   string
	chars, line         int
	markChars, markLine int
}

func newReader(s string) *reader {
	s = strings.TrimPrefix(s, "\ufeff")
	return &reader{s: s, line: 1, markLine: 1}
}

func (r *reader) hasNext() bool { return r.chars < len(r.s) }

func (r *reader) setMark() { r.markChars, r.markLine = r.chars, r.line }

func (r *reader) peek(n int) string {
	end := r.chars + n
	if end > len(r.s) {
		end = len(r.s)
	}
	return r.s[r.chars:end]
}

func (r *reader) advance(s string) {
	r.chars += len(s)
	r.line += len(reNewline.FindAllString(s, -1))
}

func (r *reader) readRegex(re *regexp.Regexp) ([]string, error) {
	loc := re.FindStringSubmatchIndex(r.s[r.chars:])
	if loc == nil || loc[0] != 0 {
		return nil, parseErr{}
	}
	base := r.chars
	r.advance(r.s[r.chars : r.chars+loc[1]])
	var groups []string
	for i := 2; i+1 < len(loc); i += 2 {
		if loc[i] < 0 {
			groups = append(groups, "")
			continue
		}
		groups = append(groups, r.s[base+loc[i]:base+loc[i+1]])
	}
	return groups, nil
}

func decodeEscapes(re *regexp.Regexp, s string) string {
	return re.ReplaceAllStringFunc(s, func(m string) string {
		// codecs.decode(m, "unicode-escape") for a 2-char escape.
		if len(m) == 2 && m[0] == '\\' {
			switch m[1] {
			case '\\':
				return "\\"
			case '\'':
				return "'"
			case '"':
				return "\""
			case 'a':
				return "\a"
			case 'b':
				return "\b"
			case 'f':
				return "\f"
			case 'n':
				return "\n"
			case 'r':
				return "\r"
			case 't':
				return "\t"
			case 'v':
				return "\v"
			}
		}
		return m
	})
}

func parseKey(r *reader) (string, bool, error) {
	ch := r.peek(1)
	if ch == "#" {
		return "", false, nil
	}
	if ch == "'" {
		g, err := r.readRegex(reSingleQuotedKey)
		if err != nil {
			return "", false, err
		}
		return g[0], true, nil
	}
	g, err := r.readRegex(reUnquotedKey)
	if err != nil {
		return "", false, err
	}
	return g[0], true, nil
}

func parseValue(r *reader) (string, error) {
	ch := r.peek(1)
	switch ch {
	case "'":
		g, err := r.readRegex(reSingleQuotedValue)
		if err != nil {
			return "", err
		}
		return decodeEscapes(reSingleQuoteEscapes, g[0]), nil
	case "\"":
		g, err := r.readRegex(reDoubleQuotedValue)
		if err != nil {
			return "", err
		}
		return decodeEscapes(reDoubleQuoteEscapes, g[0]), nil
	case "", "\n", "\r":
		return "", nil
	default:
		g, err := r.readRegex(reUnquotedValue)
		if err != nil {
			return "", err
		}
		return strings.TrimRight(reUnquotedInlineComment.ReplaceAllString(g[0], ""), " \t"), nil
	}
}

// Binding is one dotenv assignment (python-dotenv Binding, value=nil for a bare key).
type Binding struct {
	Key   *string
	Value *string
}

func parseBinding(r *reader) Binding {
	r.setMark()
	if _, err := r.readRegex(reMultilineWhitespace); err != nil {
		return Binding{}
	}
	if !r.hasNext() {
		return Binding{}
	}
	if _, err := r.readRegex(reExport); err != nil {
		return rest(r)
	}
	key, ok, err := parseKey(r)
	if err != nil {
		return rest(r)
	}
	var keyPtr *string
	if ok {
		keyPtr = &key
	}
	if _, err := r.readRegex(reWhitespace); err != nil {
		return rest(r)
	}
	var valuePtr *string
	if r.peek(1) == "=" {
		g, err := r.readRegex(reEqualSign)
		if err != nil {
			return rest(r)
		}
		if len(g[0]) > 1 && r.peek(1) == "#" {
			s := ""
			valuePtr = &s
		} else {
			v, err := parseValue(r)
			if err != nil {
				return rest(r)
			}
			valuePtr = &v
		}
	}
	_, _ = r.readRegex(reComment)
	_, _ = r.readRegex(reEndOfLine)
	return Binding{Key: keyPtr, Value: valuePtr}
}

func rest(r *reader) Binding {
	_, _ = r.readRegex(reRestOfLine)
	return Binding{}
}

// ParseBindings tokenizes a dotenv document in file order (python-dotenv parse_stream).
func ParseBindings(text string) []Binding {
	r := newReader(text)
	var out []Binding
	for r.hasNext() {
		out = append(out, parseBinding(r))
	}
	return out
}

// Parse returns the last non-nil assignment per name (load_env_file).
func Parse(text string) map[string]string {
	m := map[string]string{}
	for _, b := range ParseBindings(text) {
		if b.Key != nil && b.Value != nil {
			m[*b.Key] = *b.Value
		}
	}
	return m
}

// DecodeBytes strips a UTF-8 BOM and decodes as UTF-8, falling back to latin-1.
func DecodeBytes(raw []byte) string {
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	if utf8.Valid(raw) {
		return string(raw)
	}
	// latin-1: every byte is a code point
	var b strings.Builder
	b.Grow(len(raw))
	for _, c := range raw {
		b.WriteRune(rune(c))
	}
	return b.String()
}

// Quote is hermes_cli.config._quote_env_value.
func Quote(value string) string {
	if value == "" {
		return value
	}
	if !strings.ContainsAny(value, "#\"'") && !containsSpace(value) {
		return value
	}
	escaped := strings.ReplaceAll(value, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return `"` + escaped + `"`
}

func containsSpace(s string) bool {
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\v' || r == '\f' || r == 0x85 || r == 0xA0 {
			return true
		}
	}
	return false
}

// LineDefinesKey is _env_line_defines_key (POSIX: case-sensitive).
func LineDefinesKey(line, key string) bool {
	stripped := strings.TrimSpace(line)
	if strings.HasPrefix(stripped, "export ") {
		stripped = strings.TrimLeft(stripped[7:], " \t")
	}
	name, rest, ok := strings.Cut(stripped, "=")
	if !ok {
		return false
	}
	_ = rest
	return strings.TrimSpace(name) == key
}

// SanitizeLines is _sanitize_env_lines.
func SanitizeLines(lines []string) []string {
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		raw := strings.TrimRight(line, "\r\n")
		stripped := strings.TrimSpace(raw)
		if stripped == "" || strings.HasPrefix(stripped, "#") {
			out = append(out, raw+"\n")
		} else {
			out = append(out, stripped+"\n")
		}
	}
	return out
}

// FormatAssignment returns "KEY=value\n" with quoting applied.
func FormatAssignment(key, value string) string {
	return fmt.Sprintf("%s=%s\n", key, Quote(value))
}

// WithoutAssignments removes whole bindings, including quoted multiline
// values, without matching assignment-like text inside another value.
func WithoutAssignments(text string, keys []string) (string, []string) {
	r := newReader(text)
	var out strings.Builder
	out.WriteString(strings.TrimSuffix(text, r.s))
	matched := map[string]bool{}
	for r.hasNext() {
		begin := r.chars
		binding := parseBinding(r)
		if r.chars <= begin {
			out.WriteString(r.s[begin:])
			break
		}
		chunk := r.s[begin:r.chars]
		remove := false
		if binding.Key != nil {
			for _, key := range keys {
				if *binding.Key == key {
					matched[key] = true
					remove = true
					break
				}
			}
		}
		if remove {
			leading := chunk[:len(chunk)-len(strings.TrimLeft(chunk, "\t \r\n"))]
			if i := strings.LastIndexAny(leading, "\r\n"); i >= 0 {
				out.WriteString(leading[:i+1])
			}
		} else {
			out.WriteString(chunk)
		}
	}
	var removed []string
	for _, key := range keys {
		if matched[key] {
			removed = append(removed, key)
		}
	}
	return out.String(), removed
}
