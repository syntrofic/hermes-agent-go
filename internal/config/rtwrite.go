package config

import (
	"errors"
	"math"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"gopkg.in/yaml.v3"
)

// RoundTripMerge is official utils.files.atomic_roundtrip_yaml_save's merge step: new_state is
// merged onto the document in src the way ruamel round-trip mode does it — keys keep their
// order, untouched nodes keep their text and comments, changed scalars are re-rendered, new
// keys are appended after the mapping's last entry (after any comments attached to it),
// keys absent from state are deleted, sequences merge element-wise, flow collections stay flow.
// Deliberate gaps (documented in D291): ruamel re-indents every block to 2/4/2; Go keeps the
// author's indentation for untouched blocks. ok=false from the caller's view never happens;
// unrecoverable shapes fall back to a fresh render of the affected subtree.
func RoundTripMerge(src []byte, state *pyval.Map) ([]byte, error) {
	return roundTripMerge(src, state, nil)
}

// RoundTripMergeFresh is RoundTripMerge where the values at the dotted *fresh* paths are new
// Python objects rather than the loaded CommentedSeq/CommentedMap mutated in place: ruamel emits
// a freshly assigned list or dict in block style, so a flow-style value there is re-rendered
// (official PluginSelection._render assigns sorted() lists to plugins.enabled / plugins.disabled).
func RoundTripMergeFresh(src []byte, state *pyval.Map, fresh ...string) ([]byte, error) {
	return roundTripMerge(src, state, fresh)
}

func roundTripMerge(src []byte, state *pyval.Map, fresh []string) ([]byte, error) {
	if strings.TrimSpace(string(src)) == "" {
		return []byte(rtRenderDoc(state)), nil
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(src, &doc); err != nil {
		return nil, err
	}
	if doc.Kind == 0 || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode || doc.Content[0].Style&yaml.FlowStyle != 0 {
		return []byte(rtRenderDoc(state)), nil
	}
	if norm := blankWhitespaceLines(string(src), doc.Content[0]); norm != string(src) {
		src = []byte(norm)
		doc = yaml.Node{}
		if err := yaml.Unmarshal(src, &doc); err != nil {
			return nil, err
		}
	}
	w := newRTW(string(src))
	root := doc.Content[0]
	// ruamel does not re-emit an explicit document start marker.
	for i, l := range w.lines {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if t == "---" || strings.HasPrefix(t, "--- ") {
			w.edit(w.lineOff[i], w.lineOff[i+1], "")
		}
		break
	}
	for _, path := range fresh {
		if v := rtLookup(root, strings.Split(path, ".")); v != nil {
			if w.fresh == nil {
				w.fresh = map[*yaml.Node]bool{}
			}
			w.fresh[v] = true
		}
	}
	cur, _ := pyvalOf(root).(*pyval.Map)
	if len(state.Keys) == 0 {
		start := w.lineOff[root.Content[0].Line-1]
		w.edit(start, len(w.src), "{}\n")
		return []byte(w.apply()), nil
	}
	if err := w.mergeMap(root, cur, state, len(w.lines)+1, false); err != nil {
		return []byte(rtRenderDoc(state)), nil
	}
	return []byte(rtReindent(w.apply())), nil
}

func rtRenderDoc(state *pyval.Map) string {
	if state == nil || len(state.Keys) == 0 {
		return "{}\n"
	}
	return pyval.YAMLDump(rtValue(state)) + "\n"
}

// rtValue is _rt_value: YAML 1.1-ambiguous strings are force-double-quoted at every depth.
func rtValue(v any) any {
	switch x := v.(type) {
	case *pyval.Map:
		m := pyval.NewMap()
		for _, k := range x.Keys {
			m.Set(k, rtValue(x.M[k]))
		}
		return m
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = rtValue(e)
		}
		return out
	case string:
		switch strings.ToLower(x) {
		case "y", "n", "yes", "no", "true", "false", "on", "off", "null", "~":
			return pyval.DQString(x)
		}
	case nil:
		return pyval.RTNull{}
	case float64:
		return pyval.RTFloat(x)
	}
	return v
}

func pyvalOf(n *yaml.Node) any {
	b, err := yaml.Marshal(&yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{stripComments(n)}})
	if err != nil {
		return nil
	}
	v, _ := pyval.FromYAML(b)
	return v
}

func stripComments(n *yaml.Node) *yaml.Node {
	c := *n
	c.HeadComment, c.LineComment, c.FootComment = "", "", ""
	if len(n.Content) > 0 {
		c.Content = make([]*yaml.Node, len(n.Content))
		for i, ch := range n.Content {
			c.Content[i] = stripComments(ch)
		}
	}
	return &c
}

type rtEdit struct {
	start, end int
	text       string
	seq        int
}

type rtw struct {
	src     string
	lines   []string
	lineOff []int
	edits   []rtEdit
	fresh   map[*yaml.Node]bool // value nodes re-rendered in block style (RoundTripMergeFresh)
}

// rtLookup is the value node at *path* under mapping *n* (nil when absent).
func rtLookup(n *yaml.Node, path []string) *yaml.Node {
	for _, part := range path {
		if n == nil || n.Kind != yaml.MappingNode {
			return nil
		}
		var next *yaml.Node
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value == part {
				next = n.Content[i+1]
			}
		}
		n = next
	}
	return n
}

func newRTW(src string) *rtw {
	w := &rtw{src: src}
	off := 0
	for off < len(src) {
		i := strings.IndexByte(src[off:], '\n')
		if i < 0 {
			w.lines = append(w.lines, src[off:])
			w.lineOff = append(w.lineOff, off)
			off = len(src)
			break
		}
		w.lines = append(w.lines, src[off:off+i+1])
		w.lineOff = append(w.lineOff, off)
		off += i + 1
	}
	w.lineOff = append(w.lineOff, len(src))
	return w
}

func (w *rtw) edit(start, end int, text string) {
	w.edits = append(w.edits, rtEdit{start: start, end: end, text: text})
}

func (w *rtw) apply() string {
	// Apply back to front. At one offset a removal goes first, then insertions in reverse
	// creation order, so an insertion created earlier (a nested mapping's new keys) ends up
	// before one created later (its parent's new keys).
	for i := range w.edits {
		w.edits[i].seq = i
	}
	sort.Slice(w.edits, func(i, j int) bool {
		a, b := w.edits[i], w.edits[j]
		if a.start != b.start {
			return a.start > b.start
		}
		if a.end != b.end {
			return a.end > b.end
		}
		return a.seq > b.seq
	})
	out := w.src
	for _, e := range w.edits {
		out = out[:e.start] + e.text + out[e.end:]
	}
	if out != "" && !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	return out
}

// lineStart is the byte offset of 1-based line l (len(src) past the end).
func (w *rtw) lineStart(l int) int {
	if l-1 >= len(w.lineOff) {
		return len(w.src)
	}
	if l < 1 {
		return 0
	}
	return w.lineOff[l-1]
}

// off converts a yaml.v3 1-based line/column (columns count characters) to a byte offset.
func (w *rtw) off(line, col int) int {
	if line-1 >= len(w.lines) {
		return len(w.src)
	}
	s := w.lines[line-1]
	b := 0
	for i := 1; i < col && b < len(s); i++ {
		_, sz := utf8.DecodeRuneInString(s[b:])
		b += sz
	}
	return w.lineOff[line-1] + b
}

func (w *rtw) nodeOff(n *yaml.Node) int { return w.off(n.Line, n.Column) }

// lastContentLine is the last line in [from, to) that is neither blank nor comment-only.
func (w *rtw) lastContentLine(from, to int) int {
	for l := to - 1; l > from; l-- {
		if l-1 < len(w.lines) {
			t := strings.TrimSpace(w.lines[l-1])
			if t != "" && !strings.HasPrefix(t, "#") {
				return l
			}
		}
	}
	return from
}

// lineEndNoNL is the offset of the newline ending line l (or end of text).
func (w *rtw) lineEndNoNL(l int) int {
	s := w.lines[l-1]
	return w.lineOff[l-1] + len(strings.TrimRight(s, "\n"))
}

// tokenEnd is where a scalar or flow node's text ends (exclusive), for nodes that start and end
// on one line; block scalars extend to their last content line inside [n.Line, regionEnd).
func (w *rtw) tokenEnd(n *yaml.Node, regionEnd int) int {
	start := w.nodeOff(n)
	lineEnd := w.lineEndNoNL(n.Line)
	s := w.src[start:lineEnd]
	switch {
	case n.Kind == yaml.MappingNode || n.Kind == yaml.SequenceNode:
		if e, ok := flowEnd(w.src, start); ok {
			return e
		}
		return lineEnd
	case n.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0:
		return w.lineEndNoNL(w.lastContentLine(n.Line, regionEnd))
	case n.Style&yaml.DoubleQuotedStyle != 0:
		for i := 1; i < len(s); i++ {
			if s[i] == '\\' {
				i++
				continue
			}
			if s[i] == '"' {
				return start + i + 1
			}
		}
		return lineEnd
	case n.Style&yaml.SingleQuotedStyle != 0:
		for i := 1; i < len(s); i++ {
			if s[i] == '\'' {
				if i+1 < len(s) && s[i+1] == '\'' {
					i++
					continue
				}
				return start + i + 1
			}
		}
		return lineEnd
	}
	if i := strings.Index(s, " #"); i >= 0 {
		s = s[:i]
	}
	return start + len(strings.TrimRight(s, " \t"))
}

func flowEnd(src string, start int) (int, bool) {
	depth := 0
	for i := start; i < len(src); i++ {
		switch src[i] {
		case '[', '{':
			depth++
		case ']', '}':
			depth--
			if depth == 0 {
				return i + 1, true
			}
		case '"':
			for i++; i < len(src) && src[i] != '"'; i++ {
				if src[i] == '\\' {
					i++
				}
			}
		case '\'':
			for i++; i < len(src); i++ {
				if src[i] == '\'' {
					if i+1 < len(src) && src[i+1] == '\'' {
						i++
						continue
					}
					break
				}
			}
		}
	}
	return 0, false
}

// keyEnd is where a mapping key's text ends.
func (w *rtw) keyEnd(k *yaml.Node) int {
	if k.Style&(yaml.SingleQuotedStyle|yaml.DoubleQuotedStyle) != 0 {
		return w.tokenEnd(k, k.Line+1)
	}
	start := w.nodeOff(k)
	s := w.src[start:w.lineEndNoNL(k.Line)]
	for i := 0; i < len(s); i++ {
		if s[i] == ':' && (i+1 == len(s) || s[i+1] == ' ' || s[i+1] == '\t') {
			return start + len(strings.TrimRight(s[:i], " \t"))
		}
	}
	return start + len(s)
}

// colonEnd is the offset just past the ':' that follows key node k.
func (w *rtw) colonEnd(k *yaml.Node) int {
	e := w.keyEnd(k)
	for e < len(w.src) && (w.src[e] == ' ' || w.src[e] == '\t') {
		e++
	}
	if e < len(w.src) && w.src[e] == ':' {
		return e + 1
	}
	return e
}

func isEmptyNull(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.Value == "" && n.Style == 0 && n.ShortTag() == "!!null"
}

var errRerender = errors.New("rerender")

func isFlow(n *yaml.Node) bool { return n.Style&yaml.FlowStyle != 0 }

func (w *rtw) mergeMap(n *yaml.Node, cur *pyval.Map, want *pyval.Map, regionEnd int, dashLine bool) error {
	keys := n.Content
	nk := len(keys) / 2
	indent := keys[0].Column - 1
	entryEnd := func(i int) int {
		if i+1 < nk {
			return keys[2*(i+1)].Line
		}
		return regionEnd
	}
	present := map[string]int{}
	for i := 0; i < nk; i++ {
		present[keys[2*i].Value] = i
	}
	for i := 0; i < nk; i++ {
		k := keys[2*i]
		if _, keep := want.M[k.Value]; keep {
			continue
		}
		if i == 0 && dashLine {
			return errRerender
		}
		w.edit(w.lineStart(k.Line), w.lineStart(entryEnd(i)), "")
	}
	for i := 0; i < nk; i++ {
		k, v := keys[2*i], keys[2*i+1]
		nv, keep := want.M[k.Value]
		if !keep {
			continue
		}
		var cv any
		if cur != nil {
			cv = cur.M[k.Value]
		}
		if err := w.mergeItem(k, v, cv, nv, entryEnd(i), indent); err != nil {
			return err
		}
	}
	var add strings.Builder
	for _, key := range want.Keys {
		if _, ok := present[key]; ok {
			continue
		}
		add.WriteString(rtEntry(key, want.M[key], indent))
	}
	if add.Len() > 0 {
		at := w.lineStart(regionEnd)
		text := add.String()
		if at == len(w.src) && !strings.HasSuffix(w.src, "\n") {
			text = "\n" + text
		}
		w.edit(at, at, text)
	}
	return nil
}

func rtEntry(key string, v any, indent int) string {
	m := pyval.NewMap()
	m.Set(key, rtValue(v))
	return indentLines(pyval.YAMLDump(m), indent)
}

func indentLines(block string, indent int) string {
	pad := strings.Repeat(" ", indent)
	var b strings.Builder
	for _, l := range strings.Split(block, "\n") {
		b.WriteString(pad + l + "\n")
	}
	return b.String()
}

// rtBlockValue renders a non-empty collection as the lines following "key:" at keyIndent.
func rtBlockValue(v any, keyIndent int) string {
	m := pyval.NewMap()
	m.Set("k", rtValue(v))
	full := pyval.YAMLDump(m)
	body := full[strings.IndexByte(full, '\n')+1:]
	return indentLines(body, keyIndent)
}

func isNonEmptyColl(v any) bool {
	switch x := v.(type) {
	case *pyval.Map:
		return len(x.Keys) > 0
	case []any:
		return len(x) > 0
	}
	return false
}

func rtFlow(v any) string {
	switch x := v.(type) {
	case *pyval.Map:
		parts := make([]string, 0, len(x.Keys))
		for _, k := range x.Keys {
			parts = append(parts, pyval.YAMLDump(k)+": "+rtFlow(x.M[k]))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case []any:
		parts := make([]string, 0, len(x))
		for _, e := range x {
			parts = append(parts, rtFlow(e))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	return pyval.YAMLDump(rtValue(v))
}

// pyUnchanged is _unchanged: Python equality, but a bool<->int flip is a change.
func pyUnchanged(a, b any) bool {
	_, ab := a.(bool)
	_, bb := b.(bool)
	if ab != bb {
		return false
	}
	return pyEqual(a, b)
}

func pyEqual(a, b any) bool {
	if fa, ok := pyNum(a); ok {
		if fb, ok := pyNum(b); ok {
			return fa == fb || (math.IsNaN(fa) && math.IsNaN(fb) && false)
		}
		return false
	}
	switch x := a.(type) {
	case *pyval.Map:
		y, ok := b.(*pyval.Map)
		if !ok || len(x.Keys) != len(y.Keys) {
			return false
		}
		for _, k := range x.Keys {
			yv, ok := y.M[k]
			if !ok || !pyEqual(x.M[k], yv) {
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
			if !pyEqual(x[i], y[i]) {
				return false
			}
		}
		return true
	case string:
		y, ok := b.(string)
		return ok && x == y
	case nil:
		return b == nil
	}
	return pyval.JSONDumps(a) == pyval.JSONDumps(b)
}

func pyNum(v any) (float64, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case int64:
		return float64(x), true
	case float64:
		return x, true
	}
	return 0, false
}

func (w *rtw) mergeItem(k, v *yaml.Node, cur, want any, entryEnd, keyIndent int) error {
	wm, wantMap := want.(*pyval.Map)
	wl, wantList := want.([]any)
	if w.fresh[v] && isFlow(v) && (wantMap || wantList) && len(v.Content) > 0 && ((wantList && len(wl) > 0) || (wantMap && len(wm.Keys) > 0)) {
		w.replaceValue(k, v, want, entryEnd, keyIndent)
		return nil
	}
	switch {
	case wantMap && v.Kind == yaml.MappingNode && len(v.Content) > 0 && !isFlow(v) && len(wm.Keys) > 0:
		cm, _ := cur.(*pyval.Map)
		return w.mergeMap(v, cm, wm, entryEnd, false)
	case wantList && v.Kind == yaml.SequenceNode && len(v.Content) > 0 && !isFlow(v) && len(wl) > 0:
		cl, _ := cur.([]any)
		return w.mergeSeq(v, cl, wl, entryEnd)
	case (wantMap || wantList) && isFlow(v) && len(v.Content) > 0 && ((wantMap && v.Kind == yaml.MappingNode) || (wantList && v.Kind == yaml.SequenceNode)):
		if !pyEqual(cur, want) {
			w.editKeepComment(w.nodeOff(v), w.tokenEnd(v, entryEnd), rtFlow(want))
		}
		return nil
	case !wantMap && !wantList && pyUnchanged(cur, want):
		w.canonScalar(k, v)
		return nil
	}
	w.replaceValue(k, v, want, entryEnd, keyIndent)
	return nil
}

// canonScalar re-renders untouched plain booleans and nulls the way ruamel's emitter does.
func (w *rtw) canonScalar(k, v *yaml.Node) {
	if v.Kind != yaml.ScalarNode || v.Style != 0 {
		return
	}
	val, ok := pyvalOf(v), true
	switch x := val.(type) {
	case bool:
		t := "false"
		if x {
			t = "true"
		}
		if v.Value != t {
			w.edit(w.nodeOff(v), w.tokenEnd(v, v.Line+1), t)
		}
	case nil:
		if v.Value != "" && ok {
			w.edit(w.colonEnd(k), w.tokenEnd(v, v.Line+1), "")
		}
	}
}

func (w *rtw) replaceValue(k, v *yaml.Node, want any, entryEnd, keyIndent int) {
	block := v.Kind != yaml.ScalarNode && !isFlow(v) && len(v.Content) > 0
	var start, end int
	switch {
	case isEmptyNull(v) || block:
		start = w.colonEnd(k)
		if block {
			end = w.lineEndNoNL(w.lastContentLine(v.Line, entryEnd))
		} else {
			end = start
		}
	default:
		start, end = w.nodeOff(v), w.tokenEnd(v, entryEnd)
	}
	sep := ""
	if start == w.colonEnd(k) {
		sep = " "
	}
	if isNonEmptyColl(want) {
		head := ""
		if !block && v.Line == k.Line {
			// An inline comment after the old scalar stays on the key line at its column.
			lineEnd := w.lineEndNoNL(k.Line)
			if end <= lineEnd {
				rest := w.src[end:lineEnd]
				if trim := strings.TrimLeft(rest, " \t"); strings.HasPrefix(trim, "#") {
					ls := w.lineOff[k.Line-1]
					col := utf8.RuneCountInString(w.src[ls:end]) + len(rest) - len(trim)
					pad := col - utf8.RuneCountInString(w.src[ls:w.colonEnd(k)])
					if pad < 1 {
						pad = 1
					}
					head = strings.Repeat(" ", pad) + trim
					end = lineEnd
				}
			}
		}
		w.edit(w.colonEnd(k), end, head+"\n"+strings.TrimSuffix(rtBlockValue(want, keyIndent), "\n"))
		return
	}
	if s, ok := want.(string); ok && v.Kind == yaml.ScalarNode && v.Style&yaml.LiteralStyle != 0 {
		ind := "|-"
		if strings.HasSuffix(s, "\n") {
			ind, s = "|", strings.TrimSuffix(s, "\n")
		}
		w.edit(start, end, sep+ind+"\n"+strings.TrimSuffix(indentLines(s, keyIndent+2), "\n"))
		return
	}
	text := pyval.YAMLDump(rtValue(want))
	if want == nil {
		start, sep, text = w.colonEnd(k), "", ""
	}
	w.editKeepComment(start, end, sep+text)
}

// editKeepComment replaces [start,end) on one line and, when an inline comment follows, keeps
// the comment at its original column (at least one space away), as ruamel's emitter does.
func (w *rtw) editKeepComment(start, end int, text string) {
	lineNo := sort.SearchInts(w.lineOff, start+1) // 1-based line containing start
	if lineNo < 1 || lineNo > len(w.lines) {
		w.edit(start, end, text)
		return
	}
	lineEnd := w.lineEndNoNL(lineNo)
	if end > lineEnd {
		w.edit(start, end, text)
		return
	}
	rest := w.src[end:lineEnd]
	trim := strings.TrimLeft(rest, " \t")
	if !strings.HasPrefix(trim, "#") {
		w.edit(start, end, text)
		return
	}
	ls := w.lineOff[lineNo-1]
	commentCol := utf8.RuneCountInString(w.src[ls:end]) + (len(rest) - len(trim))
	newCol := utf8.RuneCountInString(w.src[ls:start]) + utf8.RuneCountInString(text)
	pad := commentCol - newCol
	if pad < 1 {
		pad = 1
	}
	w.edit(start, end+len(rest)-len(trim), text+strings.Repeat(" ", pad))
}

func (w *rtw) mergeSeq(n *yaml.Node, cur, want []any, regionEnd int) error {
	items := n.Content
	dashCol := items[0].Column - 3
	if dashCol < 0 {
		dashCol = 0
	}
	itemEnd := func(i int) int {
		if i+1 < len(items) {
			return items[i+1].Line
		}
		return regionEnd
	}
	for i := len(want); i < len(items); i++ {
		w.edit(w.lineStart(items[i].Line), w.lineStart(itemEnd(i)), "")
	}
	for i := 0; i < len(items) && i < len(want); i++ {
		it := items[i]
		var cv any
		if i < len(cur) {
			cv = cur[i]
		}
		nv := want[i]
		wm, isMap := nv.(*pyval.Map)
		_, isList := nv.([]any)
		var err error
		switch {
		case isMap && it.Kind == yaml.MappingNode && !isFlow(it) && len(it.Content) > 0 && len(wm.Keys) > 0:
			cm, _ := cv.(*pyval.Map)
			err = w.mergeMap(it, cm, wm, itemEnd(i), it.Line == items[i].Line)
		case (isMap || isList) && isFlow(it) && len(it.Content) > 0 && ((isMap && it.Kind == yaml.MappingNode) || (isList && it.Kind == yaml.SequenceNode)):
			if !pyEqual(cv, nv) {
				w.editKeepComment(w.nodeOff(it), w.tokenEnd(it, itemEnd(i)), rtFlow(nv))
			}
		case !isMap && !isList && it.Kind == yaml.ScalarNode && pyUnchanged(cv, nv):
		case !isMap && !isList && it.Kind == yaml.ScalarNode && !isEmptyNull(it) && it.Style&(yaml.LiteralStyle|yaml.FoldedStyle) == 0:
			w.editKeepComment(w.nodeOff(it), w.tokenEnd(it, itemEnd(i)), pyval.YAMLDump(rtValue(nv)))
		default:
			err = errRerender
		}
		if err == errRerender {
			w.rerenderItem(it, nv, itemEnd(i), dashCol)
		} else if err != nil {
			return err
		}
	}
	if len(want) > len(items) {
		var b strings.Builder
		for _, nv := range want[len(items):] {
			b.WriteString(rtSeqItem(nv, dashCol))
		}
		at := w.lineStart(regionEnd)
		w.edit(at, at, b.String())
	}
	return nil
}

func rtSeqItem(v any, dashCol int) string {
	full := pyval.YAMLDump([]any{rtValue(v)}) // top-level list: dash at column 2
	var b strings.Builder
	for _, l := range strings.Split(full, "\n") {
		b.WriteString(strings.Repeat(" ", dashCol) + strings.TrimPrefix(l, "  ") + "\n")
	}
	return b.String()
}

// rerenderItem replaces a whole sequence item (dash included) with a fresh render; any
// comments inside it are dropped, as ruamel drops them when the item's first key goes.
func (w *rtw) rerenderItem(it *yaml.Node, v any, end, dashCol int) {
	start := w.off(it.Line, it.Column) - 2
	if start < w.lineStart(it.Line) {
		start = w.lineStart(it.Line)
	}
	stop := w.lineEndNoNL(w.lastContentLine(it.Line, end))
	text := strings.TrimSuffix(rtSeqItem(v, dashCol), "\n")
	text = strings.TrimPrefix(text, strings.Repeat(" ", dashCol))
	w.edit(start, stop, text)
}

// blankWhitespaceLines empties whitespace-only lines outside block scalars: ruamel's emitter
// re-writes comment/blank runs without the trailing spaces.
func blankWhitespaceLines(src string, root *yaml.Node) string {
	keep := map[int]bool{}
	var walk func(n *yaml.Node, next int)
	walk = func(n *yaml.Node, next int) {
		if n.Kind == yaml.ScalarNode && n.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
			for l := n.Line; l < next; l++ {
				keep[l] = true
			}
		}
		for i, c := range n.Content {
			nx := next
			if i+1 < len(n.Content) {
				nx = n.Content[i+1].Line
			}
			walk(c, nx)
		}
	}
	walk(root, 1<<30)
	lines := strings.SplitAfter(src, "\n")
	changed := false
	for i, l := range lines {
		if keep[i+1] {
			continue
		}
		body := strings.TrimRight(l, "\n")
		if body != "" && strings.TrimSpace(body) == "" {
			lines[i] = strings.TrimLeft(l, " \t")
			changed = true
		}
	}
	if !changed {
		return src
	}
	return strings.Join(lines, "")
}
