// Package redact ports the official force-redaction pipeline (agent/redact.py and
// its helper modules, v0.23.6). Patterns are dumped from the official modules by
// scripts/dump_redact_patterns.py into data/patterns.json and compiled here with a
// Python-to-.NET (regexp2) syntax translator, so no pattern is retyped by hand.
package redact

import (
	"fmt"
	"strings"
	"sync"

	"github.com/dlclark/regexp2"
)

// Python re flag bits as dumped (re.I=2, re.M=8, re.S=16, re.X=64).
const (
	pyI = 2
	pyM = 8
	pyS = 16
	pyX = 64
)

// Python str-pattern classes: \s is str.isspace() (incl. \x1c-\x1f, \x85), \w is
// isalnum() or '_'. .NET's \s/\w differ, so both are spelled out.
const (
	pySpaceBody = `\t\n\v\f\r \x1c-\x1f\x85\xa0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000`
	pyWordBody  = `\p{L}\p{N}_`
)

// translatePy rewrites Python `re` syntax into regexp2 syntax: named groups,
// named backreferences, possessive quantifiers (atomic groups), \Z, \U, \s, \w, \b.
func translatePy(p string) (string, error) {
	t, _, err := translatePyNames(p)
	return t, err
}

// translatePyNames also returns Python's group-name → number map. Named groups are
// emitted unnamed: .NET numbers named groups after all unnamed ones, Python numbers
// them left to right, and callers index m.groups() by Python numbers.
func translatePyNames(p string) (string, map[string]int, error) {
	names := map[string]int{}
	ngroups := 0
	var out strings.Builder
	rs := []rune(p)
	n := len(rs)
	// atomStart[i] = output offset where the most recent atom at nesting level i began.
	type frame struct {
		start    int
		lastAtom int
	}
	stack := []frame{{start: 0, lastAtom: -1}}
	top := func() *frame { return &stack[len(stack)-1] }
	setAtom := func(at int) { top().lastAtom = at }
	i := 0
	for i < n {
		c := rs[i]
		switch {
		case c == '\\':
			if i+1 >= n {
				return "", nil, fmt.Errorf("trailing backslash")
			}
			at := out.Len()
			e := rs[i+1]
			switch e {
			case 's':
				out.WriteString("[" + pySpaceBody + "]")
			case 'S':
				out.WriteString("[^" + pySpaceBody + "]")
			case 'w':
				out.WriteString("[" + pyWordBody + "]")
			case 'W':
				out.WriteString("[^" + pyWordBody + "]")
			case 'b':
				out.WriteString(`(?:(?<=[` + pyWordBody + `])(?![` + pyWordBody + `])|(?<![` + pyWordBody + `])(?=[` + pyWordBody + `]))`)
			case 'B':
				out.WriteString(`(?:(?<=[` + pyWordBody + `])(?=[` + pyWordBody + `])|(?<![` + pyWordBody + `])(?![` + pyWordBody + `]))`)
			case 'Z':
				out.WriteString(`\z`)
			case 'U':
				if i+9 >= n+0 && i+9 > n {
					return "", nil, fmt.Errorf("short \\U")
				}
				var v rune
				fmt.Sscanf(string(rs[i+2:i+10]), "%x", &v)
				out.WriteString(escapeRune(v))
				i += 10
				setAtom(at)
				continue
			default:
				out.WriteRune('\\')
				out.WriteRune(e)
				if e == 'x' {
					out.WriteString(string(rs[i+2 : i+4]))
					i += 4
					setAtom(at)
					continue
				}
				if e == 'u' {
					out.WriteString(string(rs[i+2 : i+6]))
					i += 6
					setAtom(at)
					continue
				}
			}
			i += 2
			setAtom(at)
		case c == '[':
			at := out.Len()
			j := i + 1
			out.WriteRune('[')
			if j < n && rs[j] == '^' {
				out.WriteRune('^')
				j++
			}
			first := true
			for j < n && (first || rs[j] != ']') {
				first = false
				ch := rs[j]
				if ch == '\\' {
					e := rs[j+1]
					switch e {
					case 's':
						out.WriteString(pySpaceBody)
					case 'w':
						out.WriteString(pyWordBody)
					case 'b':
						out.WriteString(`\x08`)
					case 'U':
						var v rune
						fmt.Sscanf(string(rs[j+2:j+10]), "%x", &v)
						out.WriteString(escapeRune(v))
						j += 10
						continue
					default:
						out.WriteRune('\\')
						out.WriteRune(e)
					}
					j += 2
					continue
				}
				if ch == '[' {
					out.WriteString(`\[`)
				} else if ch == ']' {
					out.WriteString(`\]`)
				} else {
					out.WriteRune(ch)
				}
				j++
			}
			if j >= n {
				return "", nil, fmt.Errorf("unterminated class")
			}
			out.WriteRune(']')
			i = j + 1
			setAtom(at)
		case c == '(':
			start := out.Len()
			if i+2 < n && rs[i+1] == '?' && rs[i+2] == 'P' {
				if rs[i+3] == '<' {
					j := i + 4
					for rs[j] != '>' {
						j++
					}
					ngroups++
					names[string(rs[i+4:j])] = ngroups
					out.WriteString("(")
					i = j + 1
				} else if rs[i+3] == '=' {
					j := i + 4
					for rs[j] != ')' {
						j++
					}
					out.WriteString(fmt.Sprintf(`\k<%d>`, names[string(rs[i+4:j])]))
					i = j + 1
					setAtom(start)
					continue
				}
			} else if i+2 < n && rs[i+1] == '?' && rs[i+2] == '(' {
				// (?(name)yes|no): conditionals refer to Python group names/numbers.
				j := i + 3
				for rs[j] != ')' {
					j++
				}
				ref := string(rs[i+3 : j])
				if num, ok := names[ref]; ok {
					ref = fmt.Sprint(num)
				}
				out.WriteString("(?(" + ref + ")")
				i = j + 1
			} else if i+1 < n && rs[i+1] == '?' && i+2 < n && (rs[i+2] == '#') {
				j := i
				for rs[j] != ')' {
					j++
				}
				i = j + 1
				continue
			} else {
				if !(i+1 < n && rs[i+1] == '?') {
					ngroups++
				}
				out.WriteRune('(')
				i++
			}
			stack = append(stack, frame{start: start, lastAtom: -1})
		case c == ')':
			if len(stack) == 1 {
				return "", nil, fmt.Errorf("unbalanced )")
			}
			f := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			out.WriteRune(')')
			i++
			setAtom(f.start)
		case c == '*' || c == '+' || c == '?' || (c == '{' && isQuant(rs, i)):
			j := i
			if c == '{' {
				for rs[j] != '}' {
					j++
				}
			}
			j++
			q := string(rs[i:j])
			if c == '{' && strings.HasPrefix(q, "{,") {
				q = "{0," + q[2:]
			}
			if j < n && rs[j] == '+' {
				at := top().lastAtom
				if at < 0 {
					return "", nil, fmt.Errorf("possessive without atom")
				}
				s := out.String()
				out.Reset()
				out.WriteString(s[:at] + "(?>" + s[at:] + q + ")")
				j++
				setAtom(at)
			} else {
				out.WriteString(q)
				if j < n && rs[j] == '?' {
					out.WriteRune('?')
					j++
				}
			}
			i = j
		default:
			at := out.Len()
			if c == '|' {
				out.WriteRune(c)
				top().lastAtom = -1
				i++
				continue
			}
			out.WriteRune(c)
			i++
			setAtom(at)
		}
	}
	return out.String(), names, nil
}

func isQuant(rs []rune, i int) bool {
	j := i + 1
	digits := 0
	for j < len(rs) && (rs[j] >= '0' && rs[j] <= '9' || rs[j] == ',') {
		digits++
		j++
	}
	return digits > 0 && j < len(rs) && rs[j] == '}'
}

func escapeRune(v rune) string {
	if v < 0x10000 {
		return fmt.Sprintf(`\u%04X`, v)
	}
	return regexp2.Escape(string(v))
}

// Re is a compiled Python pattern.
type Re struct {
	src   string
	names map[string]int
	flags int
	re    *regexp2.Regexp
	once  sync.Once
	match *regexp2.Regexp // \A-anchored, for re.match
	at    *regexp2.Regexp // \G-anchored, for pattern.match(s, pos)
	full  *regexp2.Regexp // \A(?:...)\z, for re.fullmatch
}

func opts(flags int) regexp2.RegexOptions {
	var o regexp2.RegexOptions
	if flags&pyI != 0 {
		o |= regexp2.IgnoreCase
	}
	if flags&pyM != 0 {
		o |= regexp2.Multiline
	}
	if flags&pyS != 0 {
		o |= regexp2.Singleline
	}
	if flags&pyX != 0 {
		o |= regexp2.IgnorePatternWhitespace
	}
	return o
}

// Compile translates and compiles a Python pattern.
func Compile(p string, flags int) (*Re, error) {
	t, names, err := translatePyNames(p)
	if err != nil {
		return nil, fmt.Errorf("translate %q: %w", p, err)
	}
	re, err := regexp2.Compile(t, opts(flags))
	if err != nil {
		return nil, fmt.Errorf("compile %q: %w", t, err)
	}
	return &Re{src: t, names: names, flags: flags, re: re}, nil
}

// MustCompile is Compile that panics.
func MustCompile(p string, flags int) *Re {
	r, err := Compile(p, flags)
	if err != nil {
		panic(err)
	}
	return r
}

var inlineCache sync.Map

// inline is the module-level re.search/re.fullmatch(pattern, …) cache.
func inline(p string, flags int) *Re {
	k := fmt.Sprint(flags, "\x00", p)
	if v, ok := inlineCache.Load(k); ok {
		return v.(*Re)
	}
	r := MustCompile(p, flags)
	inlineCache.Store(k, r)
	return r
}

func (r *Re) anchored() {
	r.once.Do(func() {
		r.match = regexp2.MustCompile(`\A(?:`+r.src+`)`, opts(r.flags))
		r.full = regexp2.MustCompile(`\A(?:`+r.src+`)\z`, opts(r.flags))
		r.at = regexp2.MustCompile(`\G(?:`+r.src+`)`, opts(r.flags))
	})
}

// M is a match: rune offsets, like Python str indices.
type M struct {
	m    *regexp2.Match
	r    *Re
	subj []rune
}

func (m *M) Start() int     { return m.m.Index }
func (m *M) End() int       { return m.m.Index + m.m.Length }
func (m *M) Group0() string { return m.m.String() }

// Group returns group n (number or name); ok=false when it did not participate.
func (m *M) group(g *regexp2.Group) (string, bool) {
	if g == nil || len(g.Captures) == 0 {
		return "", false
	}
	return g.String(), true
}
func (m *M) G(n int) string           { s, _ := m.group(m.m.GroupByNumber(n)); return s }
func (m *M) GOK(n int) (string, bool) { return m.group(m.m.GroupByNumber(n)) }
func (m *M) num(name string) int {
	n, ok := m.r.names[name]
	if !ok {
		panic("redact: no group " + name)
	}
	return n
}
func (m *M) N(name string) string           { return m.G(m.num(name)) }
func (m *M) NOK(name string) (string, bool) { return m.GOK(m.num(name)) }

// Groups is m.groups(): ok[i] is false for a group that did not participate (None).
func (m *M) Groups() ([]string, []bool) {
	n := len(m.m.Groups()) - 1
	vals, oks := make([]string, n), make([]bool, n)
	for i := 1; i <= n; i++ {
		vals[i-1], oks[i-1] = m.GOK(i)
	}
	return vals, oks
}

// Runes is m.string (the whole subject) as runes.
func (m *M) Runes() []rune { return m.subj }
func (m *M) GStart(n int) int {
	g := m.m.GroupByNumber(n)
	if g == nil || len(g.Captures) == 0 {
		return -1
	}
	return g.Index
}
func (m *M) GEnd(n int) int {
	g := m.m.GroupByNumber(n)
	if g == nil || len(g.Captures) == 0 {
		return -1
	}
	return g.Index + g.Length
}
func (m *M) NStart(name string) int { return m.GStart(m.num(name)) }
func (m *M) NEnd(name string) int   { return m.GEnd(m.num(name)) }

func wrap(r *Re, m *regexp2.Match, err error, subj []rune) *M {
	if err != nil || m == nil {
		return nil
	}
	return &M{m: m, r: r, subj: subj}
}

// Search is re.search.
func (r *Re) Search(s string) *M {
	rs := []rune(s)
	m, err := r.re.FindRunesMatch(rs)
	return wrap(r, m, err, rs)
}

// SearchFrom is pattern.search(s, pos) (pos in runes, lookbehind sees before pos).
func (r *Re) SearchFrom(rs []rune, pos int) *M {
	m, err := r.re.FindRunesMatchStartingAt(rs, pos)
	return wrap(r, m, err, rs)
}

// Match is re.match.
func (r *Re) Match(s string) *M {
	r.anchored()
	rs := []rune(s)
	m, err := r.match.FindRunesMatch(rs)
	return wrap(r, m, err, rs)
}

// FullMatch is re.fullmatch.
func (r *Re) FullMatch(s string) *M {
	r.anchored()
	rs := []rune(s)
	m, err := r.full.FindRunesMatch(rs)
	return wrap(r, m, err, rs)
}

// MatchString reports re.search(...) is not None.
func (r *Re) MatchString(s string) bool { return r.Search(s) != nil }

// FindAll is re.finditer.
func (r *Re) FindAll(s string) []*M {
	var res []*M
	rs := []rune(s)
	m, err := r.re.FindRunesMatch(rs)
	for err == nil && m != nil {
		res = append(res, &M{m: m, r: r, subj: rs})
		m, err = r.re.FindNextMatch(m)
	}
	return res
}

// Sub is re.sub with a callback.
func (r *Re) Sub(s string, f func(*M) string) string { return r.SubN(s, f, 0) }

// SubN is re.sub with count (count<=0 means all).
func (r *Re) SubN(s string, f func(*M) string, count int) string {
	rs := []rune(s)
	m, err := r.re.FindRunesMatch(rs)
	if err != nil || m == nil {
		return s
	}
	var out strings.Builder
	last, n := 0, 0
	for err == nil && m != nil {
		out.WriteString(string(rs[last:m.Index]))
		out.WriteString(f(&M{m: m, r: r, subj: rs}))
		last = m.Index + m.Length
		n++
		if count > 0 && n >= count {
			break
		}
		m, err = r.re.FindNextMatch(m)
	}
	out.WriteString(string(rs[last:]))
	return out.String()
}

// Split is re.split without capture groups in the pattern.
func (r *Re) Split(s string) []string {
	rs := []rune(s)
	var out []string
	last := 0
	for _, m := range r.FindAll(s) {
		out = append(out, string(rs[last:m.Start()]))
		last = m.End()
	}
	return append(out, string(rs[last:]))
}

// MatchAt is pattern.match(s, pos) on runes.
func (r *Re) MatchAt(rs []rune, pos int) *M {
	r.anchored()
	if pos > len(rs) {
		return nil
	}
	m, err := r.at.FindRunesMatchStartingAt(rs, pos)
	if err != nil || m == nil || m.Index != pos {
		return nil
	}
	return &M{m: m, r: r, subj: rs}
}

// SearchRange is pattern.search(s, pos, endpos) on runes.
func (r *Re) SearchRange(rs []rune, pos, endpos int) *M {
	if endpos > len(rs) {
		endpos = len(rs)
	}
	if pos > endpos {
		return nil
	}
	m, err := r.re.FindRunesMatchStartingAt(rs[:endpos:endpos], pos)
	return wrap(r, m, err, rs[:endpos:endpos])
}

// FullMatchRunes is fullmatch on a rune slice.
func (r *Re) FullMatchRunes(rs []rune) *M { return r.FullMatch(string(rs)) }
