package config

import (
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"gopkg.in/yaml.v3"
)

// rtReindent applies ruamel's re-emission layout to a merged document: hermes' YAML instance
// dumps with mapping indent 2 and sequence indent 4 / offset 2, so every block key or dash moves
// to its canonical column whatever the author wrote (zero-indented "- x" lists, 4-space maps).
// Dash-to-content gaps become one space ("- a: 1"), a sequence nested directly in a sequence item
// starts three spaces after the outer dash ("-   - x"), block-scalar bodies sit two columns past
// their key, and inline comments keep their absolute column (at least one space away). Full-line
// comments are left where they were, as ruamel re-emits their stored text verbatim.
func rtReindent(src string) string {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(src), &doc); err != nil || len(doc.Content) == 0 {
		return src
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode || root.Style&yaml.FlowStyle != 0 {
		return src
	}
	lines := strings.SplitAfter(src, "\n")
	runes := make([][]rune, len(lines))
	for i, l := range lines {
		runes[i] = []rune(strings.TrimSuffix(l, "\n"))
	}
	r := &reindenter{lines: runes, newIndent: map[int]int{}, delta: map[int]int{}, gaps: map[int][]gapFix{}, drop: map[int]bool{}}
	r.walkMap(root, 0, 1<<30)
	changed := false
	for i := range lines {
		ln := i + 1
		nl := strings.HasSuffix(lines[i], "\n")
		if r.drop[ln] {
			lines[i] = ""
			changed = true
			continue
		}
		out, ok := r.render(ln)
		if !ok {
			continue
		}
		if nl {
			out += "\n"
		}
		if out != lines[i] {
			lines[i] = out
			changed = true
		}
	}
	if !changed {
		return src
	}
	return strings.Join(lines, "")
}

type gapFix struct {
	from, to, gap int // replace runes [from,to) with gap spaces, or with text when set
	text          *string
}

type reindenter struct {
	lines     [][]rune
	newIndent map[int]int // structural line -> new leading column
	delta     map[int]int // continuation line -> column shift
	gaps      map[int][]gapFix
	drop      map[int]bool
}

func (r *reindenter) line(l int) []rune {
	if l < 1 || l > len(r.lines) {
		return nil
	}
	return r.lines[l-1]
}

func leadingSpaces(rs []rune) int {
	n := 0
	for n < len(rs) && rs[n] == ' ' {
		n++
	}
	return n
}

func (r *reindenter) firstOnLine(l, col int) bool {
	rs := r.line(l)
	return col <= len(rs) && leadingSpaces(rs) == col
}

func (r *reindenter) setStructural(l, col, target int) {
	if r.firstOnLine(l, col) {
		r.newIndent[l] = target
	}
}

// shiftOf is the net column change of structural line l (0 when untouched).
func (r *reindenter) shiftOf(l int) int {
	if t, ok := r.newIndent[l]; ok {
		return t - leadingSpaces(r.line(l))
	}
	return 0
}

func nodeEndLine(n *yaml.Node) int {
	end := n.Line
	for _, c := range n.Content {
		if e := nodeEndLine(c); e > end {
			end = e
		}
	}
	if n.Kind == yaml.ScalarNode {
		end += strings.Count(strings.TrimRight(n.Value, "\n"), "\n")
	}
	return end
}

func isBlockColl(n *yaml.Node) bool {
	return (n.Kind == yaml.MappingNode || n.Kind == yaml.SequenceNode) && n.Style&yaml.FlowStyle == 0 && len(n.Content) > 0
}

// continuation marks lines (from, to) owned by a value as following ownerLine's shift.
func (r *reindenter) continuation(from, to, ownerLine int) {
	for l := from; l <= to && l <= len(r.lines); l++ {
		rs := r.line(l)
		t := strings.TrimSpace(string(rs))
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if _, ok := r.newIndent[l]; ok {
			continue
		}
		if _, ok := r.delta[l]; !ok {
			r.delta[l] = r.shiftOf(ownerLine)
		}
	}
}

func (r *reindenter) value(v *yaml.Node, ownerLine, col, next int) {
	switch {
	case v.Kind == yaml.AliasNode:
	case isBlockColl(v) && v.Kind == yaml.MappingNode:
		r.walkMap(v, col, next)
	case isBlockColl(v) && v.Kind == yaml.SequenceNode:
		r.walkSeq(v, col, next)
	case v.Kind == yaml.ScalarNode && v.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0:
		minInd := -1
		end := next - 1
		if end > len(r.lines) {
			end = len(r.lines)
		}
		last := v.Line
		for l := v.Line + 1; l <= end; l++ {
			rs := r.line(l)
			if strings.TrimSpace(string(rs)) == "" {
				continue
			}
			if ind := leadingSpaces(rs); minInd < 0 || ind < minInd {
				minInd = ind
			}
			last = l
		}
		if minInd < 0 {
			return
		}
		for l := v.Line + 1; l <= last; l++ {
			if strings.TrimSpace(string(r.line(l))) != "" {
				r.delta[l] = col - minInd
			}
		}
	default:
		if r.joinMultiline(v, ownerLine, next) {
			return
		}
		if v.Kind == yaml.ScalarNode && v.Style == 0 {
			if txt, ok := pyval.RuamelNumberText(v.Value); ok && txt != v.Value {
				c := v.Column - 1
				if rs := r.line(v.Line); c+len([]rune(v.Value)) <= len(rs) && string(rs[c:c+len([]rune(v.Value))]) == v.Value {
					r.gaps[v.Line] = append(r.gaps[v.Line], gapFix{from: c, to: c + len([]rune(v.Value)), text: &txt})
				}
			}
		}
		end := nodeEndLine(v)
		if end >= next {
			end = next - 1
		}
		r.continuation(v.Line+1, end, ownerLine)
	}
}

func (r *reindenter) walkMap(n *yaml.Node, col, next int) {
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		nx := next
		if i+2 < len(n.Content) {
			nx = n.Content[i+2].Line
		}
		r.setStructural(k.Line, k.Column-1, col)
		if k.Line != v.Line || !isBlockColl(v) {
			r.value(v, k.Line, col+2, nx)
		} else {
			r.value(v, k.Line, col+2, nx)
		}
	}
}

// dashBefore finds the '-' indicator column preceding item content at (l, c), or -1.
func (r *reindenter) dashBefore(l, c int) int {
	rs := r.line(l)
	j := c - 1
	for j >= 0 && j < len(rs) && rs[j] == ' ' {
		j--
	}
	if j >= 0 && j < len(rs) && rs[j] == '-' {
		return j
	}
	return -1
}

func (r *reindenter) walkSeq(n *yaml.Node, col, next int) {
	for i, it := range n.Content {
		nx := next
		if i+1 < len(n.Content) {
			nx = n.Content[i+1].Line
		}
		startLine, startCol := it.Line, it.Column-1
		if isBlockColl(it) && it.Kind == yaml.MappingNode {
			startLine, startCol = it.Content[0].Line, it.Content[0].Column-1
		}
		d := r.dashBefore(startLine, startCol)
		if d < 0 {
			continue // dash on its own line or unusual layout: leave as written
		}
		r.setStructural(startLine, d, col)
		gap := 1
		inner := col + 2
		if isBlockColl(it) && it.Kind == yaml.SequenceNode {
			gap, inner = 3, col+4
		}
		r.gaps[startLine] = append(r.gaps[startLine], gapFix{from: d + 1, to: startCol, gap: gap})
		switch {
		case isBlockColl(it) && it.Kind == yaml.MappingNode:
			r.walkMapInSeq(it, inner, nx)
		case isBlockColl(it) && it.Kind == yaml.SequenceNode:
			r.walkSeq(it, inner, nx)
		default:
			r.value(it, startLine, inner, nx)
		}
	}
}

func (r *reindenter) walkMapInSeq(n *yaml.Node, col, next int) {
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		nx := next
		if i+2 < len(n.Content) {
			nx = n.Content[i+2].Line
		}
		if i > 0 {
			r.setStructural(k.Line, k.Column-1, col)
		}
		r.value(v, k.Line, col+2, nx)
	}
}

// commentStart finds an inline comment ('#' after whitespace, outside quotes), or -1.
func commentStart(rs []rune, from int) int {
	var q rune
	for i := from; i < len(rs); i++ {
		c := rs[i]
		switch {
		case q != 0:
			if c == q {
				if q == '\'' && i+1 < len(rs) && rs[i+1] == '\'' {
					i++
					continue
				}
				q = 0
			} else if q == '"' && c == '\\' {
				i++
			}
		case c == '\'' || c == '"':
			if i == 0 || strings.ContainsRune(" \t[{,:-?", rs[i-1]) {
				q = c
			}
		case c == '#':
			if i > 0 && (rs[i-1] == ' ' || rs[i-1] == '\t') {
				return i
			}
		}
	}
	return -1
}

func (r *reindenter) render(l int) (string, bool) {
	rs := r.line(l)
	lead := leadingSpaces(rs)
	var shift int
	if t, ok := r.newIndent[l]; ok {
		shift = t - lead
	} else if d, ok := r.delta[l]; ok {
		shift = d
	} else if len(r.gaps[l]) == 0 {
		return "", false
	}
	gaps := append([]gapFix(nil), r.gaps[l]...)
	sort.Slice(gaps, func(i, j int) bool { return gaps[i].from < gaps[j].from })
	cs := -1
	if _, structural := r.newIndent[l]; structural || len(gaps) > 0 {
		cs = commentStart(rs, lead)
	}
	end := len(rs)
	if cs >= 0 {
		end = cs
	}
	var b []rune
	newLead := lead + shift
	if newLead < 0 {
		newLead = 0
	}
	b = append(b, []rune(strings.Repeat(" ", newLead))...)
	pos := lead
	for _, g := range gaps {
		if g.from < pos || g.to > end || g.from > g.to {
			continue
		}
		b = append(b, rs[pos:g.from]...)
		if g.text != nil {
			b = append(b, []rune(*g.text)...)
		} else {
			b = append(b, []rune(strings.Repeat(" ", g.gap))...)
		}
		pos = g.to
	}
	b = append(b, rs[pos:end]...)
	if cs < 0 {
		return string(b), true
	}
	body := []rune(strings.TrimRight(string(b), " \t"))
	pad := cs - len(body)
	if pad < 1 {
		pad = 1
	}
	return string(body) + strings.Repeat(" ", pad) + string(rs[cs:]), true
}

// joinMultiline re-emits a plain/quoted scalar or flow collection that the author wrapped over
// several lines on one line, as ruamel does. true when it handled v.
func (r *reindenter) joinMultiline(v *yaml.Node, ownerLine, next int) bool {
	c := v.Column - 1
	rs := r.line(v.Line)
	if c < 0 || c > len(rs) {
		return false
	}
	var endLine, endCol int
	var text string
	switch {
	case (v.Kind == yaml.MappingNode || v.Kind == yaml.SequenceNode) && v.Style&yaml.FlowStyle != 0:
		l, col, ok := r.flowClose(v.Line, c)
		if !ok || l == v.Line {
			return false
		}
		endLine, endCol = l, col+1
		text = rtFlow(pyvalOf(v))
	case v.Kind == yaml.ScalarNode && v.Style&(yaml.LiteralStyle|yaml.FoldedStyle|yaml.TaggedStyle) == 0:
		if strings.Contains(v.Value, "\n") || v.Style&(yaml.SingleQuotedStyle|yaml.DoubleQuotedStyle) != 0 {
			return false
		}
		ownerInd := leadingSpaces(r.line(ownerLine))
		last := v.Line
		for l := v.Line + 1; l < next && l <= len(r.lines); l++ {
			t := strings.TrimSpace(string(r.line(l)))
			if t == "" || strings.HasPrefix(t, "#") {
				break
			}
			if leadingSpaces(r.line(l)) <= ownerInd {
				break
			}
			last = l
		}
		if last == v.Line {
			return false
		}
		endLine = last
		lr := r.line(last)
		endCol = len(lr)
		if cs := commentStart(lr, leadingSpaces(lr)); cs >= 0 {
			endCol = len([]rune(strings.TrimRight(string(lr[:cs]), " \t")))
		}
		text = v.Value
	default:
		return false
	}
	tail := string(r.line(endLine)[endCol:])
	full := text + tail
	r.gaps[v.Line] = append(r.gaps[v.Line], gapFix{from: c, to: len(rs), text: &full})
	for l := v.Line + 1; l <= endLine; l++ {
		r.drop[l] = true
	}
	return true
}

// flowClose finds the bracket closing the flow collection opened at (l, c).
func (r *reindenter) flowClose(l, c int) (int, int, bool) {
	depth := 0
	var q rune
	for ln := l; ln <= len(r.lines); ln++ {
		rs := r.line(ln)
		start := 0
		if ln == l {
			start = c
		}
		for i := start; i < len(rs); i++ {
			ch := rs[i]
			if q != 0 {
				if ch == q {
					if q == '\'' && i+1 < len(rs) && rs[i+1] == '\'' {
						i++
						continue
					}
					q = 0
				} else if q == '"' && ch == '\\' {
					i++
				}
				continue
			}
			switch ch {
			case '\'', '"':
				q = ch
			case '#':
				if i > 0 && rs[i-1] == ' ' {
					i = len(rs)
				}
			case '[', '{':
				depth++
			case ']', '}':
				depth--
				if depth == 0 {
					return ln, i, true
				}
			}
		}
	}
	return 0, 0, false
}
