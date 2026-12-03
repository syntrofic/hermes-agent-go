package tools

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Official agent/redact_browser_input.py typography. Display-only: the tool
// itself always receives the untouched code.

const typedMask = "'***'"

var (
	typingCallRe = regexp.MustCompile(`\b(?:fill_input|type_text)\s*\(|insertText`)
	valueAssign  = regexp.MustCompile(`\.value\s*=`)
	strPrefix    = regexp.MustCompile(`[fFrRbBuU]{1,2}`)
	sourceLine   = regexp.MustCompile(`[^\r\n]*(?:\r\n|\r|\n)|[^\r\n]+`)
	commentRe    = regexp.MustCompile(`#[^\r\n]*`)
)

var quoteDelims = []string{"'''", `"""`, `\'`, `\"`, "\\`", "'", `"`, "`"}

type maskSpan struct {
	start, end int
	repl       string
}

// MaskTypedBrowserText is official mask_typed_browser_text: every value a
// browser_exec snippet types into a page is replaced by *** for display.
func MaskTypedBrowserText(code string) (out string) {
	out = code
	defer func() {
		if rec := recover(); rec != nil {
			out = applyMasks(code, literalRegions(code, 0, len(code)))
		}
	}()
	masks, err := typedMasks(code)
	if err != nil {
		masks = literalRegions(code, 0, len(code))
	}
	out = applyMasks(code, masks)
	return out
}

func applyMasks(code string, masks []maskSpan) string {
	sort.Slice(masks, func(i, j int) bool {
		if masks[i].start != masks[j].start {
			return masks[i].start < masks[j].start
		}
		return masks[i].end > masks[j].end
	})
	var b strings.Builder
	pos := 0
	for _, m := range masks {
		if m.start < pos {
			continue
		}
		b.WriteString(code[pos:m.start])
		b.WriteString(m.repl)
		pos = m.end
	}
	b.WriteString(code[pos:])
	return b.String()
}

func literalEnd(code string, start int) (prefix, quote string, end int, ok bool) {
	if start < 0 || start >= len(code) {
		return "", "", start, false
	}
	if loc := strPrefix.FindStringIndex(code[start:]); loc != nil && loc[0] == 0 {
		// official: prefix only when followed by a quote or backslash
		after := start + loc[1]
		if after < len(code) {
			c := code[after]
			if c == '"' || c == '\'' || c == '`' || c == '\\' {
				prefix = code[start:after]
				start = after
			}
		}
	}
	quote = ""
	for _, q := range quoteDelims {
		if strings.HasPrefix(code[start:], q) {
			quote = q
			break
		}
	}
	if quote == "" {
		return "", "", start, false
	}
	i := start + len(quote)
	multiline := len(quote) == 3
	for i < len(code) {
		if strings.HasPrefix(code[i:], quote) {
			return prefix, quote, i + len(quote), true
		}
		if !multiline && (code[i] == '\r' || code[i] == '\n') {
			break
		}
		if code[i] == '\\' {
			i += 2
			continue
		}
		i++
	}
	// unclosed: official returns (prefix, "", i)
	return prefix, "", i, true
}

func skipComment(code string, i int) int {
	if m := commentRe.FindStringIndex(code[i:]); m != nil && m[0] == 0 {
		return i + m[1]
	}
	return i + 1
}

func literalMask(code string, start int) (maskSpan, bool) {
	prefix, quote, end, ok := literalEnd(code, start)
	if !ok {
		return maskSpan{}, false
	}
	if quote == "" {
		return maskSpan{start, end, prefix + "***"}, true
	}
	return maskSpan{start, end, prefix + quote + "***" + quote}, true
}

func callEnd(code string, i int) int {
	depth := 1
	for i < len(code) {
		if code[i] == '\'' || code[i] == '"' || code[i] == '`' || code[i] == '\\' {
			if _, _, end, ok := literalEnd(code, i); ok {
				if end <= i {
					i++
					continue
				}
				i = end
				continue
			}
		}
		if code[i] == '#' {
			i = skipComment(code, i)
			continue
		}
		switch code[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
		i++
	}
	return i
}

func literalRegions(code string, start, end int) []maskSpan {
	var out []maskSpan
	i, commentEnd := start, start
	for i < end {
		if code[i] == '#' && i >= commentEnd {
			commentEnd = skipComment(code, i)
		}
		if code[i] == '\'' || code[i] == '"' || code[i] == '`' || code[i] == '\\' {
			prefix, quote, litEnd, ok := literalEnd(code, i)
			if ok {
				if quote == "" && i >= commentEnd {
					out = append(out, maskSpan{i, max(end, litEnd), prefix + "***"})
					break
				}
				if quote == "" {
					out = append(out, maskSpan{i, litEnd, prefix + "***"})
				} else {
					out = append(out, maskSpan{i, litEnd, prefix + quote + "***" + quote})
				}
				if litEnd <= i {
					i++
					continue
				}
				i = litEnd
				continue
			}
		}
		i++
	}
	return out
}

func unparsedMasks(code string) []maskSpan {
	var out []maskSpan
	for _, m := range typingCallRe.FindAllStringIndex(code, -1) {
		out = append(out, literalRegions(code, m[1], callEnd(code, m[1]))...)
	}
	return out
}

func valueAssignMasks(code string) []maskSpan {
	var out []maskSpan
	for _, m := range valueAssign.FindAllStringIndex(code, -1) {
		// Official \.value\s*=(?!=)\s* — Go has no lookahead, so reject == / ===.
		end := m[1]
		if end < len(code) && code[end] == '=' {
			continue
		}
		for end < len(code) && (code[end] == ' ' || code[end] == '\t' || code[end] == '\f') {
			end++
		}
		if sp, ok := literalMask(code, end); ok {
			out = append(out, sp)
		}
	}
	return out
}

type walkGiveUp struct{}

func (walkGiveUp) Error() string { return "walk give up" }

func typedMasks(code string) (masks []maskSpan, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			if _, ok := rec.(walkGiveUp); ok {
				err = walkGiveUp{}
				masks = nil
				return
			}
			// parse or visit failure other than give-up: treat as unparsed first;
			// typography for a walk that cannot finish is decided by the caller.
			if _, ok := rec.(parseError); ok {
				masks = unparsedMasks(code)
				err = nil
				return
			}
			err = fmt.Errorf("walk: %v", rec)
			masks = nil
		}
	}()
	mod, err := parsePython(code)
	if err != nil {
		return append(unparsedMasks(code), valueAssignMasks(code)...), nil
	}
	v := &typedValues{code: code, bindings: nameBindings(mod)}
	v.visit(mod, 0)
	masks = append(append([]maskSpan{}, v.out...), valueAssignMasks(code)...)
	return masks, nil
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// --- AST (official typography subset of Python) ---

type pyNode interface {
	span() (int, int)
}

type pyConst struct{ start, end int }
type pyName struct {
	start, end int
	id         string
}
type pyJoined struct{ start, end int }
type pyList struct {
	start, end int
	elts       []pyNode
}
type pyTuple struct {
	start, end int
	elts       []pyNode
}
type pyDict struct {
	start, end int
	keys       []pyNode // nil key = **splat
	values     []pyNode
}
type pyStarred struct {
	start, end int
	value      pyNode
}
type pyCall struct {
	start, end int
	funcName   string
	funcAttr   string
	args       []pyNode
	kws        []pyKw
}
type pyKw struct {
	arg   *string // nil = **dict
	value pyNode
}
type pyAssign struct {
	targets []pyNode
	value   pyNode
}
type pyFor struct {
	target pyNode
	iter   pyNode
	body   []pyNode
}
type pyFunc struct {
	name   string
	params []string
	body   []pyNode
}
type pyExprStmt struct{ value pyNode }
type pyModule struct{ body []pyNode }
type pyOther struct{ start, end int }

func (n pyConst) span() (int, int)    { return n.start, n.end }
func (n pyName) span() (int, int)     { return n.start, n.end }
func (n pyJoined) span() (int, int)   { return n.start, n.end }
func (n pyList) span() (int, int)     { return n.start, n.end }
func (n pyTuple) span() (int, int)    { return n.start, n.end }
func (n pyDict) span() (int, int)     { return n.start, n.end }
func (n pyStarred) span() (int, int)  { return n.start, n.end }
func (n pyCall) span() (int, int)     { return n.start, n.end }
func (n pyAssign) span() (int, int)   { return 0, 0 }
func (n pyFor) span() (int, int)      { return 0, 0 }
func (n pyFunc) span() (int, int)     { return 0, 0 }
func (n pyExprStmt) span() (int, int) { return 0, 0 }
func (n pyModule) span() (int, int)   { return 0, 0 }
func (n pyOther) span() (int, int)    { return n.start, n.end }

const maxWalkDepth = 512

type typedValues struct {
	code         string
	bindings     map[string][]pyNode
	out          []maskSpan
	followed     map[string]bool
	dictFollowed map[string]bool
}

func (v *typedValues) strings(expr pyNode, depth int) {
	if depth > maxWalkDepth {
		panic(walkGiveUp{})
	}
	if expr == nil {
		return
	}
	walkNode(expr, func(n pyNode) {
		switch n := n.(type) {
		case pyConst, pyJoined:
			s, e := n.span()
			v.out = append(v.out, maskSpan{s, e, typedMask})
		case pyName:
			if v.followed[n.id] {
				return
			}
			if v.followed == nil {
				v.followed = map[string]bool{}
			}
			v.followed[n.id] = true
			for _, bound := range v.bindings[n.id] {
				v.strings(bound, depth+1)
			}
		}
	})
}

func (v *typedValues) dictText(expr pyNode, depth int) {
	if depth > maxWalkDepth {
		panic(walkGiveUp{})
	}
	if expr == nil {
		return
	}
	switch n := expr.(type) {
	case pyDict:
		for i, key := range n.keys {
			if key == nil {
				v.dictText(n.values[i], depth+1)
				continue
			}
			if c, ok := key.(pyConst); ok {
				// official: key.value == "text"
				if v.constIs(c, "text") {
					v.strings(n.values[i], depth+1)
				}
			}
		}
	case pyName:
		if v.dictFollowed[n.id] {
			return
		}
		if v.dictFollowed == nil {
			v.dictFollowed = map[string]bool{}
		}
		v.dictFollowed[n.id] = true
		for _, bound := range v.bindings[n.id] {
			v.dictText(bound, depth+1)
		}
	}
}

func (v *typedValues) constIs(c pyConst, want string) bool {
	// The const span includes quotes; compare inner text when possible.
	if c.start < 0 || c.end > len(v.code) || c.start >= c.end {
		return false
	}
	raw := v.code[c.start:c.end]
	for _, q := range []string{"'''", `"""`, "'", `"`} {
		if strings.HasPrefix(raw, q) && strings.HasSuffix(raw, q) && len(raw) >= 2*len(q) {
			return raw[len(q):len(raw)-len(q)] == want
		}
	}
	return raw == want
}

func (v *typedValues) visit(n pyNode, depth int) {
	if n == nil {
		return
	}
	if depth > maxWalkDepth {
		panic(walkGiveUp{})
	}
	switch n := n.(type) {
	case pyModule:
		for _, s := range n.body {
			v.visit(s, depth+1)
		}
	case pyAssign:
		v.visit(n.value, depth+1)
	case pyFor:
		v.visit(n.iter, depth+1)
		for _, s := range n.body {
			v.visit(s, depth+1)
		}
	case pyFunc:
		for _, s := range n.body {
			v.visit(s, depth+1)
		}
	case pyExprStmt:
		v.visit(n.value, depth+1)
	case pyCall:
		v.visitCall(n, depth)
		for _, a := range n.args {
			v.visit(a, depth+1)
		}
		for _, kw := range n.kws {
			v.visit(kw.value, depth+1)
		}
	case pyList:
		for _, e := range n.elts {
			v.visit(e, depth+1)
		}
	case pyTuple:
		for _, e := range n.elts {
			v.visit(e, depth+1)
		}
	case pyDict:
		for i := range n.values {
			if n.keys[i] != nil {
				v.visit(n.keys[i], depth+1)
			}
			v.visit(n.values[i], depth+1)
		}
	case pyStarred:
		v.visit(n.value, depth+1)
	}
}

func (v *typedValues) visitCall(n pyCall, depth int) {
	name := n.funcName
	if name == "" {
		name = n.funcAttr
	}
	pos, isTyping := 0, false
	switch name {
	case "fill_input":
		pos, isTyping = 1, true
	case "type_text":
		pos, isTyping = 0, true
	}
	if isTyping {
		for i, arg := range n.args {
			if i == pos {
				v.strings(arg, depth+1)
			} else if _, ok := arg.(pyStarred); ok {
				v.strings(arg, depth+1)
			}
		}
		for _, kw := range n.kws {
			if kw.arg != nil && *kw.arg == "text" {
				v.strings(kw.value, depth+1)
			} else if kw.arg == nil {
				v.dictText(kw.value, depth+1)
			}
		}
		return
	}
	if isInsertText(n, v) {
		for _, kw := range n.kws {
			if kw.arg != nil && *kw.arg == "text" {
				v.strings(kw.value, depth+1)
			} else {
				v.dictText(kw.value, depth+1)
			}
		}
		for _, arg := range n.args {
			v.dictText(arg, depth+1)
		}
	}
}

func isInsertText(n pyCall, v *typedValues) bool {
	check := func(node pyNode) bool {
		c, ok := node.(pyConst)
		if !ok {
			return false
		}
		if c.start < 0 || c.end > len(v.code) || c.start >= c.end {
			return false
		}
		raw := v.code[c.start:c.end]
		for _, q := range []string{"'''", `"""`, "'", `"`} {
			if strings.HasPrefix(raw, q) && strings.HasSuffix(raw, q) && len(raw) >= 2*len(q) {
				raw = raw[len(q) : len(raw)-len(q)]
				break
			}
		}
		return strings.HasSuffix(raw, "insertText")
	}
	for _, a := range n.args {
		if check(a) {
			return true
		}
	}
	for _, kw := range n.kws {
		if check(kw.value) {
			return true
		}
	}
	return false
}

func walkNode(n pyNode, fn func(pyNode)) {
	if n == nil {
		return
	}
	fn(n)
	switch n := n.(type) {
	case pyList:
		for _, e := range n.elts {
			walkNode(e, fn)
		}
	case pyTuple:
		for _, e := range n.elts {
			walkNode(e, fn)
		}
	case pyDict:
		for i, k := range n.keys {
			walkNode(k, fn)
			walkNode(n.values[i], fn)
		}
	case pyStarred:
		walkNode(n.value, fn)
	case pyCall:
		for _, a := range n.args {
			walkNode(a, fn)
		}
		for _, kw := range n.kws {
			walkNode(kw.value, fn)
		}
	}
}

func bind(out map[string][]pyNode, target, value pyNode) {
	walkNode(target, func(n pyNode) {
		if name, ok := n.(pyName); ok {
			out[name.id] = append(out[name.id], value)
		}
	})
}

func callBindings(mod pyModule, out map[string][]pyNode) {
	params := map[string][]string{}
	var walk func(pyNode)
	walk = func(n pyNode) {
		if n == nil {
			return
		}
		if fn, ok := n.(pyFunc); ok {
			params[fn.name] = fn.params
			for _, s := range fn.body {
				walk(s)
			}
			return
		}
		switch t := n.(type) {
		case pyModule:
			for _, s := range t.body {
				walk(s)
			}
		case pyAssign:
			walk(t.value)
		case pyFor:
			walk(t.iter)
			for _, s := range t.body {
				walk(s)
			}
		case pyExprStmt:
			walk(t.value)
		case pyCall:
			if names, ok := params[t.funcName]; ok {
				var values []pyNode
				values = append(values, t.args...)
				for _, kw := range t.kws {
					values = append(values, kw.value)
				}
				for _, value := range values {
					for _, name := range names {
						out[name] = append(out[name], value)
					}
				}
			}
			for _, a := range t.args {
				walk(a)
			}
			for _, kw := range t.kws {
				walk(kw.value)
			}
		case pyList:
			for _, e := range t.elts {
				walk(e)
			}
		case pyTuple:
			for _, e := range t.elts {
				walk(e)
			}
		case pyFunc:
			for _, s := range t.body {
				walk(s)
			}
		}
	}
	walk(mod)
}

func nameBindings(mod pyModule) map[string][]pyNode {
	out := map[string][]pyNode{}
	var walk func(pyNode)
	walk = func(n pyNode) {
		if n == nil {
			return
		}
		switch t := n.(type) {
		case pyModule:
			for _, s := range t.body {
				walk(s)
			}
		case pyAssign:
			for _, tgt := range t.targets {
				bind(out, tgt, t.value)
			}
			walk(t.value)
		case pyFor:
			bind(out, t.target, t.iter)
			walk(t.iter)
			for _, s := range t.body {
				walk(s)
			}
		case pyFunc:
			for _, s := range t.body {
				walk(s)
			}
		case pyExprStmt:
			walk(t.value)
		case pyCall:
			for _, a := range t.args {
				walk(a)
			}
			for _, kw := range t.kws {
				walk(kw.value)
			}
		}
	}
	walk(mod)
	callBindings(mod, out)
	return out
}

// --- parser ---

type parseError struct{ msg string }

func (e parseError) Error() string { return e.msg }

type tokKind int

const (
	tokEOF tokKind = iota
	tokNL
	tokIndent
	tokDedent
	tokName
	tokNumber
	tokString
	tokFString
	tokOp
)

type token struct {
	kind       tokKind
	lit        string
	start, end int
	joined     bool // f-string
}

type lexer struct {
	code          string
	i             int
	toks          []token
	indent        []int
	atBol         bool
	paren         int
	pendingDedent int
}

func (l *lexer) peekByte() byte {
	if l.i >= len(l.code) {
		return 0
	}
	return l.code[l.i]
}

func (l *lexer) emit(k tokKind, start, end int, lit string, joined bool) {
	l.toks = append(l.toks, token{k, lit, start, end, joined})
}

func tokenize(code string) ([]token, error) {
	l := &lexer{code: code, atBol: true, indent: []int{0}}
	for l.i < len(code) || l.pendingDedent > 0 {
		if l.pendingDedent > 0 {
			l.pendingDedent--
			l.emit(tokDedent, l.i, l.i, "", false)
			continue
		}
		if l.atBol && l.paren == 0 {
			start := l.i
			ws := 0
			for l.i < len(code) && (l.code[l.i] == ' ' || l.code[l.i] == '\t') {
				if l.code[l.i] == ' ' {
					ws++
				} else {
					ws += 8
				}
				l.i++
			}
			if l.i < len(code) && l.code[l.i] == '#' {
				l.i = skipComment(l.code, l.i)
			}
			if l.i < len(code) && (l.code[l.i] == '\r' || l.code[l.i] == '\n') {
				// blank / comment-only line: do not change indent
				if l.code[l.i] == '\r' && l.i+1 < len(code) && l.code[l.i+1] == '\n' {
					l.i += 2
				} else {
					l.i++
				}
				l.atBol = true
				continue
			}
			if l.i >= len(code) {
				break
			}
			cur := l.indent[len(l.indent)-1]
			if ws > cur {
				l.indent = append(l.indent, ws)
				l.emit(tokIndent, start, l.i, "", false)
			} else if ws < cur {
				for len(l.indent) > 1 && l.indent[len(l.indent)-1] > ws {
					l.indent = l.indent[:len(l.indent)-1]
					l.emit(tokDedent, start, l.i, "", false)
				}
				if l.indent[len(l.indent)-1] != ws {
					return nil, parseError{"indent"}
				}
			}
			l.atBol = false
			continue
		}
		c := l.peekByte()
		if c == 0 {
			break
		}
		if c == ' ' || c == '\t' {
			l.i++
			continue
		}
		if c == '#' {
			l.i = skipComment(l.code, l.i)
			continue
		}
		if c == '\r' || c == '\n' {
			start := l.i
			if c == '\r' && l.i+1 < len(code) && l.code[l.i+1] == '\n' {
				l.i += 2
			} else {
				l.i++
			}
			if l.paren == 0 {
				l.emit(tokNL, start, l.i, "", false)
				l.atBol = true
			}
			// inside parens, official implicit line joining: skip newline
			continue
		}
		// string or f-string
		if isStringStart(l.code, l.i) {
			start := l.i
			joined := false
			if loc := strPrefix.FindStringIndex(l.code[l.i:]); loc != nil && loc[0] == 0 {
				pref := l.code[l.i : l.i+loc[1]]
				if strings.ContainsAny(pref, "fF") {
					joined = true
				}
			}
			prefix, quote, end, ok := literalEnd(l.code, l.i)
			_ = prefix
			if !ok || quote == "" {
				return nil, parseError{"unclosed string"}
			}
			l.i = end
			l.emit(map[bool]tokKind{true: tokFString, false: tokString}[joined], start, end, l.code[start:end], joined)
			continue
		}
		if isIdentStart(rune(c)) || c >= 0x80 {
			r, w := utf8.DecodeRuneInString(l.code[l.i:])
			if !isIdentStart(r) {
				return nil, parseError{"char"}
			}
			start := l.i
			l.i += w
			for l.i < len(code) {
				r, w = utf8.DecodeRuneInString(l.code[l.i:])
				if !isIdentPart(r) {
					break
				}
				l.i += w
			}
			l.emit(tokName, start, l.i, l.code[start:l.i], false)
			continue
		}
		if c >= '0' && c <= '9' {
			start := l.i
			for l.i < len(code) && ((l.code[l.i] >= '0' && l.code[l.i] <= '9') || l.code[l.i] == '.' || l.code[l.i] == '_') {
				l.i++
			}
			l.emit(tokNumber, start, l.i, l.code[start:l.i], false)
			continue
		}
		start := l.i
		// two-char ops
		if l.i+1 < len(code) {
			two := l.code[l.i : l.i+2]
			switch two {
			case "**", "==", "!=", "<=", ">=", "->", "//", "+=":
				l.i += 2
				l.emit(tokOp, start, l.i, two, false)
				continue
			}
		}
		l.i++
		op := l.code[start:l.i]
		switch op {
		case "(":
			l.paren++
		case ")":
			l.paren--
			if l.paren < 0 {
				return nil, parseError{"unbalanced )"}
			}
		case "[":
			l.paren++
		case "]":
			l.paren--
			if l.paren < 0 {
				return nil, parseError{"unbalanced ]"}
			}
		case "{":
			l.paren++
		case "}":
			l.paren--
			if l.paren < 0 {
				return nil, parseError{"unbalanced }"}
			}
		}
		l.emit(tokOp, start, l.i, op, false)
	}
	if l.paren != 0 {
		return nil, parseError{"unbalanced"}
	}
	for len(l.indent) > 1 {
		l.indent = l.indent[:len(l.indent)-1]
		l.emit(tokDedent, len(code), len(code), "", false)
	}
	l.emit(tokEOF, len(code), len(code), "", false)
	return l.toks, nil
}

func isStringStart(code string, i int) bool {
	_, quote, _, ok := literalEnd(code, i)
	return ok && quote != ""
}

func isIdentStart(r rune) bool {
	return r == '_' || unicode.IsLetter(r)
}

func isIdentPart(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

type parser struct {
	toks []token
	i    int
}

func (p *parser) cur() token {
	if p.i >= len(p.toks) {
		return p.toks[len(p.toks)-1]
	}
	return p.toks[p.i]
}

func (p *parser) at(kind tokKind, lit string) bool {
	t := p.cur()
	if t.kind != kind {
		return false
	}
	if lit != "" && t.lit != lit {
		return false
	}
	return true
}

func (p *parser) eat(kind tokKind, lit string) token {
	t := p.cur()
	if t.kind != kind || (lit != "" && t.lit != lit) {
		panic(parseError{fmt.Sprintf("expected %v %q got %v %q", kind, lit, t.kind, t.lit)})
	}
	p.i++
	return t
}

func (p *parser) skipNL() {
	for p.at(tokNL, "") {
		p.i++
	}
}

func parsePython(code string) (mod pyModule, err error) {
	toks, err := tokenize(code)
	if err != nil {
		return pyModule{}, err
	}
	p := &parser{toks: toks}
	defer func() {
		if rec := recover(); rec != nil {
			if e, ok := rec.(parseError); ok {
				err = e
			} else {
				err = parseError{fmt.Sprint(rec)}
			}
			mod = pyModule{}
		}
	}()
	mod = p.parseModule()
	return mod, err
}

func (p *parser) parseModule() pyModule {
	var body []pyNode
	p.skipNL()
	for !p.at(tokEOF, "") && !p.at(tokDedent, "") {
		body = append(body, p.parseStmt())
		p.skipNL()
	}
	return pyModule{body: body}
}

func (p *parser) parseSuite() []pyNode {
	p.skipNL()
	if p.at(tokOp, ":") {
		// shouldn't happen
	}
	if p.at(tokNL, "") {
		p.skipNL()
	}
	p.eat(tokIndent, "")
	var body []pyNode
	for !p.at(tokDedent, "") && !p.at(tokEOF, "") {
		body = append(body, p.parseStmt())
		p.skipNL()
	}
	p.eat(tokDedent, "")
	return body
}

func (p *parser) parseStmt() pyNode {
	p.skipNL()
	if p.at(tokName, "def") {
		return p.parseDef()
	}
	if p.at(tokName, "for") {
		return p.parseFor()
	}
	// assignment or expr
	start := p.i
	left := p.parseExprList()
	if p.at(tokOp, "=") {
		p.eat(tokOp, "=")
		right := p.parseExprList()
		return pyAssign{targets: flattenAssign(left), value: right}
	}
	p.i = start
	return pyExprStmt{value: p.parseExpr()}
}

func flattenAssign(n pyNode) []pyNode {
	if t, ok := n.(pyTuple); ok {
		return t.elts
	}
	return []pyNode{n}
}

func (p *parser) parseDef() pyNode {
	p.eat(tokName, "def")
	name := p.eat(tokName, "")
	p.eat(tokOp, "(")
	var params []string
	for !p.at(tokOp, ")") && !p.at(tokEOF, "") {
		if p.at(tokOp, ",") {
			p.i++
			continue
		}
		if p.at(tokName, "") {
			params = append(params, p.eat(tokName, "").lit)
			continue
		}
		p.i++
	}
	p.eat(tokOp, ")")
	p.eat(tokOp, ":")
	body := p.parseSuite()
	return pyFunc{name: name.lit, params: params, body: body}
}

func (p *parser) parseFor() pyNode {
	p.eat(tokName, "for")
	target := p.parseExpr()
	p.eat(tokName, "in")
	iter := p.parseExpr()
	p.eat(tokOp, ":")
	body := p.parseSuite()
	return pyFor{target: target, iter: iter, body: body}
}

func (p *parser) parseExprList() pyNode {
	first := p.parseExpr()
	if !p.at(tokOp, ",") {
		return first
	}
	elts := []pyNode{first}
	start, _ := first.span()
	end := 0
	for p.at(tokOp, ",") {
		comma := p.eat(tokOp, ",")
		end = comma.end
		if p.at(tokOp, "=") || p.at(tokNL, "") || p.at(tokEOF, "") || p.at(tokOp, ")") || p.at(tokOp, "]") || p.at(tokOp, "}") {
			break
		}
		n := p.parseExpr()
		_, end = n.span()
		elts = append(elts, n)
	}
	return pyTuple{start: start, end: end, elts: elts}
}

func (p *parser) parseExpr() pyNode {
	return p.parseOr()
}

func (p *parser) parseOr() pyNode {
	n := p.parseAnd()
	for p.at(tokName, "or") || p.at(tokName, "and") || p.at(tokOp, "+") || p.at(tokOp, "==") || p.at(tokOp, "!=") {
		p.i++
		right := p.parseAnd()
		// typography: huge + chains trigger walk give-up via visit depth
		n = pyList{elts: []pyNode{n, right}} // dummy binary as walkable children
		_ = right
	}
	return n
}

func (p *parser) parseAnd() pyNode {
	return p.parsePrimary()
}

func (p *parser) parsePrimary() pyNode {
	n := p.parseAtom()
	for {
		if p.at(tokOp, "(") {
			n = p.parseCall(n)
			continue
		}
		if p.at(tokOp, ".") {
			dot := p.eat(tokOp, ".")
			_ = dot
			if p.at(tokName, "") {
				attr := p.eat(tokName, "")
				if call, ok := n.(pyCall); ok {
					call.funcAttr = attr.lit
					n = call
				} else if name, ok := n.(pyName); ok {
					n = pyName{start: name.start, end: attr.end, id: name.id + "." + attr.lit}
				} else {
					n = pyOther{attr.start, attr.end}
				}
			}
			continue
		}
		if p.at(tokOp, "[") {
			p.eat(tokOp, "[")
			for !p.at(tokOp, "]") && !p.at(tokEOF, "") {
				p.parseExpr()
				if p.at(tokOp, ",") {
					p.i++
				} else {
					break
				}
			}
			end := p.eat(tokOp, "]")
			s, _ := n.span()
			n = pyOther{s, end.end}
			continue
		}
		break
	}
	return n
}

func (p *parser) parseCall(fn pyNode) pyCall {
	p.eat(tokOp, "(")
	var args []pyNode
	var kws []pyKw
	funcName, funcAttr := "", ""
	switch f := fn.(type) {
	case pyName:
		if strings.Contains(f.id, ".") {
			parts := strings.Split(f.id, ".")
			funcAttr = parts[len(parts)-1]
		} else {
			funcName = f.id
		}
	}
	for !p.at(tokOp, ")") && !p.at(tokEOF, "") {
		p.skipNL()
		if p.at(tokOp, ")") {
			break
		}
		if p.at(tokOp, ",") {
			p.i++
			continue
		}
		if p.at(tokOp, "**") {
			p.eat(tokOp, "**")
			val := p.parseExpr()
			kws = append(kws, pyKw{arg: nil, value: val})
			continue
		}
		if p.at(tokOp, "*") {
			star := p.eat(tokOp, "*")
			val := p.parseExpr()
			s, _ := val.span()
			if s == 0 {
				s = star.start
			}
			_, e := val.span()
			args = append(args, pyStarred{start: star.start, end: e, value: val})
			continue
		}
		// name=value keyword?
		if p.at(tokName, "") && p.i+1 < len(p.toks) && p.toks[p.i+1].kind == tokOp && p.toks[p.i+1].lit == "=" {
			name := p.eat(tokName, "")
			p.eat(tokOp, "=")
			val := p.parseExpr()
			arg := name.lit
			kws = append(kws, pyKw{arg: &arg, value: val})
			continue
		}
		args = append(args, p.parseExpr())
	}
	end := p.eat(tokOp, ")")
	s, _ := fn.span()
	return pyCall{start: s, end: end.end, funcName: funcName, funcAttr: funcAttr, args: args, kws: kws}
}

func (p *parser) parseAtom() pyNode {
	p.skipNL()
	if p.at(tokString, "") || p.at(tokFString, "") {
		return p.parseStringAtom()
	}
	if p.at(tokName, "") {
		t := p.eat(tokName, "")
		return pyName{start: t.start, end: t.end, id: t.lit}
	}
	if p.at(tokNumber, "") {
		t := p.eat(tokNumber, "")
		return pyOther{t.start, t.end}
	}
	if p.at(tokOp, "(") {
		open := p.eat(tokOp, "(")
		p.skipNL()
		if p.at(tokOp, ")") {
			close := p.eat(tokOp, ")")
			return pyTuple{start: open.start, end: close.end}
		}
		n := p.parseExprList()
		p.skipNL()
		close := p.eat(tokOp, ")")
		// parenthesized single expr stays that expr (official typography keeps parens
		// around a const because the const span is the quotes only).
		if t, ok := n.(pyTuple); ok {
			t.start, t.end = open.start, close.end
			return t
		}
		return n
	}
	if p.at(tokOp, "[") {
		open := p.eat(tokOp, "[")
		var elts []pyNode
		for !p.at(tokOp, "]") && !p.at(tokEOF, "") {
			p.skipNL()
			if p.at(tokOp, "]") {
				break
			}
			if p.at(tokOp, ",") {
				p.i++
				continue
			}
			elts = append(elts, p.parseExpr())
		}
		close := p.eat(tokOp, "]")
		return pyList{start: open.start, end: close.end, elts: elts}
	}
	if p.at(tokOp, "{") {
		return p.parseDict()
	}
	t := p.cur()
	panic(parseError{"atom at " + t.lit})
}

func (p *parser) parseStringAtom() pyNode {
	first := p.cur()
	start, end := first.start, first.end
	joined := first.kind == tokFString
	p.i++
	// official implicit concatenation of adjacent string literals is one Constant
	for p.at(tokString, "") || p.at(tokFString, "") {
		if p.cur().kind == tokFString {
			joined = true
		}
		end = p.cur().end
		p.i++
	}
	if joined {
		return pyJoined{start: start, end: end}
	}
	return pyConst{start: start, end: end}
}

func (p *parser) parseDict() pyNode {
	open := p.eat(tokOp, "{")
	var keys, values []pyNode
	for !p.at(tokOp, "}") && !p.at(tokEOF, "") {
		p.skipNL()
		if p.at(tokOp, "}") {
			break
		}
		if p.at(tokOp, ",") {
			p.i++
			continue
		}
		if p.at(tokOp, "**") {
			p.eat(tokOp, "**")
			val := p.parseExpr()
			keys = append(keys, nil)
			values = append(values, val)
			continue
		}
		key := p.parseExpr()
		p.eat(tokOp, ":")
		val := p.parseExpr()
		keys = append(keys, key)
		values = append(values, val)
	}
	close := p.eat(tokOp, "}")
	return pyDict{start: open.start, end: close.end, keys: keys, values: values}
}

// silence unused unicode in older path
var _ = unicode.ReplacementChar
