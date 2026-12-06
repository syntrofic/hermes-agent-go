package pyval

import (
	"strconv"
	"strings"
)

// LiteralEvalList is ast.literal_eval(s) restricted to what hermes config readers accept: a list
// whose items are str/int/float/True/False/None literals or nested lists/tuples. ok=false when s
// is not a list literal or fails to parse (official ValueError/SyntaxError path).
func LiteralEvalList(s string) ([]any, bool) {
	p := &litParser{s: strings.TrimSpace(s)}
	v, ok := p.value()
	if !ok {
		return nil, false
	}
	p.ws()
	if p.i != len(p.s) {
		return nil, false
	}
	l, isList := v.([]any)
	return l, isList && p.topList
}

type litParser struct {
	s       string
	i       int
	topList bool
	depth   int
}

func (p *litParser) ws() {
	for p.i < len(p.s) && strings.ContainsRune(" \t\n\r", rune(p.s[p.i])) {
		p.i++
	}
}

func (p *litParser) value() (any, bool) {
	p.ws()
	if p.i >= len(p.s) {
		return nil, false
	}
	c := p.s[p.i]
	switch {
	case c == '[' || c == '(':
		closer := byte(']')
		if c == '(' {
			closer = ')'
		}
		if p.depth == 0 {
			p.topList = c == '['
		}
		p.depth++
		p.i++
		out := []any{}
		for {
			p.ws()
			if p.i < len(p.s) && p.s[p.i] == closer {
				p.i++
				p.depth--
				return out, true
			}
			v, ok := p.value()
			if !ok {
				return nil, false
			}
			out = append(out, v)
			p.ws()
			if p.i < len(p.s) && p.s[p.i] == ',' {
				p.i++
				continue
			}
			if p.i < len(p.s) && p.s[p.i] == closer {
				continue
			}
			return nil, false
		}
	case c == '\'' || c == '"':
		var b strings.Builder
		for {
			// adjacent string literals concatenate
			q := p.s[p.i]
			p.i++
			for {
				if p.i >= len(p.s) {
					return nil, false
				}
				ch := p.s[p.i]
				if ch == q {
					p.i++
					break
				}
				if ch == '\n' {
					return nil, false
				}
				if ch == '\\' && p.i+1 < len(p.s) {
					n := p.s[p.i+1]
					switch n {
					case 'n':
						b.WriteByte('\n')
					case 't':
						b.WriteByte('\t')
					case 'r':
						b.WriteByte('\r')
					case '\\', '\'', '"':
						b.WriteByte(n)
					case '\n':
					default:
						b.WriteByte('\\')
						b.WriteByte(n)
					}
					p.i += 2
					continue
				}
				b.WriteByte(ch)
				p.i++
			}
			p.ws()
			if p.i < len(p.s) && (p.s[p.i] == '\'' || p.s[p.i] == '"') {
				continue
			}
			return b.String(), true
		}
	default:
		j := p.i
		for j < len(p.s) && !strings.ContainsRune(",])( \t\n\r", rune(p.s[j])) {
			j++
		}
		tok := p.s[p.i:j]
		p.i = j
		switch tok {
		case "True":
			return true, true
		case "False":
			return false, true
		case "None":
			return nil, true
		}
		clean := strings.ReplaceAll(tok, "_", "")
		if n, err := strconv.ParseInt(clean, 0, 64); err == nil && !(len(clean) > 1 && clean[0] == '0' && clean[1] >= '0' && clean[1] <= '9') {
			return n, true
		}
		if f, err := strconv.ParseFloat(clean, 64); err == nil && !strings.ContainsAny(clean, "xXpP") {
			return f, true
		}
		return nil, false
	}
}
