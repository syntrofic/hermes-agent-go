package redact

import (
	_ "embed"
	"encoding/json"
	"strings"
	"sync"
	"time"
	"unicode"
)

//go:embed data/debug_patterns.json
var debugPatterns []byte

var debugRules = sync.OnceValue(func() map[string]*Re {
	var doc struct {
		Patterns    map[string][]any
		Params      []string
		Unavailable string
	}
	if e := json.Unmarshal(debugPatterns, &doc); e != nil {
		panic(e)
	}
	debugParams = map[string]bool{}
	for _, p := range doc.Params {
		debugParams[p] = true
	}
	debugUnavailable = doc.Unavailable
	rules := map[string]*Re{}
	for name, spec := range doc.Patterns {
		r := MustCompile(spec[0].(string), int(spec[1].(float64)))
		r.re.MatchTimeout = 3 * time.Second
		rules[name] = r
	}
	return rules
})
var debugParams map[string]bool
var debugUnavailable = "[REDACTION UNAVAILABLE]"

// Unlike a best-effort display filter, support text must never be returned
// unchanged after a matcher failure (including a timeout).
func (r *Re) strictSub(s string, f func(*M) string) string {
	rs := []rune(s)
	m, e := r.re.FindRunesMatch(rs)
	if e != nil {
		panic(e)
	}
	if m == nil {
		return s
	}
	var b strings.Builder
	end := 0
	for m != nil {
		b.WriteString(string(rs[end:m.Index]))
		b.WriteString(f(&M{m: m, r: r, subj: rs}))
		end = m.Index + m.Length
		m, e = r.re.FindNextMatch(m)
		if e != nil {
			panic(e)
		}
	}
	b.WriteString(string(rs[end:]))
	return b.String()
}
func debugURLParam(m *M) string {
	key := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return r
		}
		return -1
	}, canonicalURLParamName(m.N("key")))
	if !debugParams[key] {
		return m.Group0()
	}
	sep := "="
	if _, ok := m.r.names["eq"]; ok {
		sep = m.N("eq")
	}
	star := "*"
	if len(sep) > 2 {
		star = sep[:len(sep)-2] + "2A"
	}
	return m.N("sep") + m.N("key") + sep + strings.Repeat(star, 3)
}

// DebugSupportText ports hermes_cli/debug_redaction.py. It is intentionally
// independent of the user's ordinary display redaction setting.
func DebugSupportText(s string) (result string) {
	if s == "" {
		return ""
	}
	defer func() {
		if recover() != nil {
			result = debugUnavailable
		}
	}()
	rules := debugRules()
	s = SensitiveText(s, Options{Force: true, RedactURLCredentials: true})
	for i := 0; i < 4; i++ {
		old := s
		s = rules["_RAW_URL_PARAM_RE"].strictSub(s, debugURLParam)
		s = rules["_ENCODED_URL_PARAM_RE"].strictSub(s, debugURLParam)
		if old == s {
			break
		}
	}
	const marker = "[REDACTED]"
	quote := func(q, v string) string { return q + v + q }
	prefix := func(m *M) string { return m.N("prefix") + marker }
	s = rules["_QUOTED_HEADER_RE"].strictSub(s, func(m *M) string { return m.N("prefix") + quote(m.N("quote"), marker) })
	s = rules["_BARE_HEADER_RE"].strictSub(s, prefix)
	s = rules["_HEADER_ARGV_RE"].strictSub(s, func(m *M) string {
		head := quote(m.N("head_quote"), "--header") + ", " + quote(m.N("name_quote"), m.N("name")) + ", "
		if scheme := m.N("scheme"); scheme != "" {
			head += quote(m.N("scheme_quote"), scheme) + ", "
		}
		return head + quote(m.N("value_quote"), marker)
	})
	s = rules["_QUOTED_ARGV_RE"].strictSub(s, func(m *M) string {
		return quote(m.N("flag_quote"), m.N("flag")) + m.N("sep") + quote(m.N("value_quote"), marker)
	})
	for _, k := range []string{"_ARG_EQUALS_RE", "_ARG_OPERAND_RE"} {
		s = rules[k].strictSub(s, func(m *M) string { return m.N("flag") + m.N("sep") + quote(m.N("quote"), marker) })
	}
	s = rules["_PLAIN_HEADER_ARG_RE"].strictSub(s, prefix)
	s = rules["_SUPPORT_BEARER_RE"].strictSub(s, prefix)
	return rules["_EMAIL_ADDRESS_RE"].strictSub(s, func(*M) string { return "[REDACTED_EMAIL]" })
}
