package argparse

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

// TerminalColumns mimics shutil.get_terminal_size().columns (COLUMNS env, then
// the tty size of stdout, then 80).
func TerminalColumns() int {
	if v := os.Getenv("COLUMNS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	var ws struct{ Row, Col, X, Y uint16 }
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, os.Stdout.Fd(), uintptr(syscall.TIOCGWINSZ), uintptr(unsafe.Pointer(&ws))); e == 0 && ws.Col > 0 {
		return int(ws.Col)
	}
	return 80
}

type fmtItem struct {
	fn func() string
}

type section struct {
	f       *formatter
	parent  *section
	heading *string
	items   []func() string
}

type formatter struct {
	prog            string
	raw             bool // RawDescriptionHelpFormatter
	indentIncrement int
	maxHelpPosition int
	width           int
	currentIndent   int
	level           int
	actionMaxLength int
	root, current   *section
}

func newFormatter(prog string, class string, width int) *formatter {
	f := &formatter{prog: prog, raw: class == "RawDescriptionHelpFormatter" || class == "RawTextHelpFormatter", indentIncrement: 2}
	if width <= 0 {
		width = TerminalColumns()
	}
	width -= 2
	mhp := 24
	alt := width - 20
	if f.indentIncrement*2 > alt {
		alt = f.indentIncrement * 2
	}
	if alt < mhp {
		mhp = alt
	}
	f.maxHelpPosition = mhp
	f.width = width
	f.root = &section{f: f}
	f.current = f.root
	return f
}

func (f *formatter) indent() { f.currentIndent += f.indentIncrement; f.level++ }
func (f *formatter) dedent() { f.currentIndent -= f.indentIncrement; f.level-- }

func (s *section) formatHelp() string {
	if s.parent != nil {
		s.f.indent()
	}
	var b strings.Builder
	for _, it := range s.items {
		b.WriteString(it())
	}
	itemHelp := b.String()
	if s.parent != nil {
		s.f.dedent()
	}
	if itemHelp == "" {
		return ""
	}
	heading := ""
	if s.heading != nil {
		heading = strings.Repeat(" ", s.f.currentIndent) + *s.heading + ":\n"
	}
	return "\n" + heading + itemHelp + "\n"
}

func (f *formatter) addItem(fn func() string) { f.current.items = append(f.current.items, fn) }

func (f *formatter) startSection(heading *string) {
	f.indent()
	s := &section{f: f, parent: f.current, heading: heading}
	f.addItem(s.formatHelp)
	f.current = s
}

func (f *formatter) endSection() {
	f.current = f.current.parent
	f.dedent()
}

func (f *formatter) addText(t *string) {
	if t != nil {
		text := *t
		f.addItem(func() string { return f.formatText(text) })
	}
}

func (f *formatter) addUsage(usage *string, p *Parser) {
	f.addItem(func() string { return f.formatUsage(usage, p) })
}

func (f *formatter) subactions(a *Action) []*Action {
	if !a.isSubparsers() {
		return nil
	}
	var out []*Action
	for _, ch := range a.ChoicesHelp {
		help := ch.Help
		if help.Suppress { // argparse prints the SUPPRESS sentinel literally for pseudo actions
			help = Text{Set: true, S: SuppressStr}
		}
		out = append(out, &Action{Kind: "_ChoicesPseudoAction", Dest: ch.Name, Help: help, Metavar: ch.Metavar, Nargs: Nargs{Kind: "none"}})
	}
	return out
}

func (f *formatter) addArgument(a *Action) {
	if a.Help.Suppress {
		return
	}
	lengths := []int{rlen(f.actionInvocation(a)) + f.currentIndent}
	f.indent()
	for _, sa := range f.subactions(a) {
		lengths = append(lengths, rlen(f.actionInvocation(sa))+f.currentIndent)
	}
	f.dedent()
	m := 0
	for _, l := range lengths {
		if l > m {
			m = l
		}
	}
	if m > f.actionMaxLength {
		f.actionMaxLength = m
	}
	f.addItem(func() string { return f.formatAction(a) })
}

func (f *formatter) formatHelp() string {
	help := f.root.formatHelp()
	if help != "" {
		// collapse runs of 3+ newlines to 2
		for strings.Contains(help, "\n\n\n") {
			help = strings.ReplaceAll(help, "\n\n\n", "\n\n")
		}
		help = strings.Trim(help, "\n") + "\n"
	}
	return help
}

func (f *formatter) formatUsage(usage *string, p *Parser) string {
	prefix := "usage: "
	var out string
	actions := p.Actions
	switch {
	case usage != nil:
		out = pyPercentProg(*usage, f.prog)
	case len(actions) == 0:
		out = f.prog
	default:
		prog := f.prog
		parts, posStart := f.actionsUsageParts(p)
		all := []string{prog}
		for _, x := range parts {
			if x != "" {
				all = append(all, x)
			}
		}
		out = strings.Join(all, " ")
		textWidth := f.width - f.currentIndent
		if rlen(prefix)+rlen(out) > textWidth {
			optParts := parts[:posStart]
			posParts := parts[posStart:]
			getLines := func(parts []string, indent string, withPrefix bool) []string {
				var lines []string
				var line []string
				indentLength := rlen(indent)
				lineLen := indentLength - 1
				if withPrefix {
					lineLen = rlen(prefix) - 1
				}
				for _, part := range parts {
					partLen := rlen(part)
					if lineLen+1+partLen > textWidth && len(line) > 0 {
						lines = append(lines, indent+strings.Join(line, " "))
						line = nil
						lineLen = indentLength - 1
					}
					line = append(line, part)
					lineLen += partLen + 1
				}
				if len(line) > 0 {
					lines = append(lines, indent+strings.Join(line, " "))
				}
				if withPrefix {
					lines[0] = runeSlice(lines[0], indentLength, 1<<30)
				}
				return lines
			}
			progLen := rlen(prog)
			var lines []string
			if float64(rlen(prefix)+progLen) <= 0.75*float64(textWidth) {
				indent := strings.Repeat(" ", rlen(prefix)+progLen+1)
				if len(optParts) > 0 {
					lines = getLines(append([]string{prog}, optParts...), indent, true)
					lines = append(lines, getLines(posParts, indent, false)...)
				} else if len(posParts) > 0 {
					lines = getLines(append([]string{prog}, posParts...), indent, true)
				} else {
					lines = []string{prog}
				}
			} else {
				indent := strings.Repeat(" ", rlen(prefix))
				all := append(append([]string{}, optParts...), posParts...)
				lines = getLines(all, indent, false)
				if len(lines) > 1 {
					lines = nil
					lines = append(lines, getLines(optParts, indent, false)...)
					lines = append(lines, getLines(posParts, indent, false)...)
				}
				lines = append([]string{prog}, lines...)
			}
			out = strings.Join(lines, "\n")
		}
		out = strings.TrimPrefix(out, prog)
		out = prog + out
	}
	return prefix + out + "\n\n"
}

func pyPercentProg(s, prog string) string {
	s = strings.ReplaceAll(s, "%(prog)s", prog)
	return strings.ReplaceAll(s, "%%", "%")
}

func (f *formatter) isLong(s string) bool { return rlen(s) > 2 }

func (f *formatter) defaultMetavarOptional(a *Action) string   { return strings.ToUpper(a.Dest) }
func (f *formatter) defaultMetavarPositional(a *Action) string { return a.Dest }

func (f *formatter) actionsUsageParts(p *Parser) ([]string, int) {
	var actions []*Action
	for _, a := range p.Actions {
		if !a.Help.Suppress {
			actions = append(actions, a)
		}
	}
	// action -> group (index into p.Mutex), -1 none; ordered by insertion
	groupOf := map[*Action]int{}
	order := []*Action{}
	for _, a := range actions {
		groupOf[a] = -1
		order = append(order, a)
	}
	for gi, g := range p.Mutex {
		for _, ai := range g.Actions {
			a := p.Actions[ai]
			if _, ok := groupOf[a]; ok {
				groupOf[a] = gi
			}
		}
	}
	remaining := map[*Action]bool{}
	for _, a := range actions {
		remaining[a] = true
	}
	pop := func(a *Action) (int, bool) {
		if !remaining[a] {
			return 0, false
		}
		delete(remaining, a)
		return groupOf[a], true
	}
	type entry struct {
		required bool
		group    []*Action
	}
	var positionals, optionals []entry
	for _, a := range actions {
		if len(a.OptionStrings) == 0 {
			g, _ := pop(a)
			if g >= 0 {
				var ga []*Action
				for _, ai := range p.Mutex[g].Actions {
					a2 := p.Actions[ai]
					if len(a2.OptionStrings) > 0 {
						if _, ok := pop(a2); ok {
							ga = append(ga, a2)
						}
					}
				}
				ga = append(ga, a)
				positionals = append(positionals, entry{p.Mutex[g].Required, ga})
			} else {
				positionals = append(positionals, entry{false, []*Action{a}})
			}
		}
	}
	for _, a := range actions {
		if len(a.OptionStrings) > 0 && remaining[a] {
			g, _ := pop(a)
			if g >= 0 {
				ga := []*Action{a}
				for _, ai := range p.Mutex[g].Actions {
					a2 := p.Actions[ai]
					if len(a2.OptionStrings) > 0 {
						if _, ok := pop(a2); ok {
							ga = append(ga, a2)
						}
					}
				}
				optionals = append(optionals, entry{p.Mutex[g].Required, ga})
			} else {
				optionals = append(optionals, entry{false, []*Action{a}})
			}
		}
	}
	var parts []string
	posStart := -1
	all := append(optionals, positionals...)
	for i, e := range all {
		start := len(parts)
		if i == len(optionals) {
			posStart = start
		}
		inGroup := len(e.group) > 1
		for _, a := range e.group {
			var part string
			if len(a.OptionStrings) == 0 {
				def := f.defaultMetavarPositional(a)
				part = f.formatArgs(a, def)
				if inGroup && len(part) > 0 && part[0] == '[' && part[len(part)-1] == ']' {
					part = part[1 : len(part)-1]
				}
			} else {
				os0 := a.OptionStrings[0]
				if a.Nargs.Kind == "int" && a.Nargs.N == 0 {
					part = f.actionFormatUsage(a)
				} else {
					def := f.defaultMetavarOptional(a)
					part = os0 + " " + f.formatArgs(a, def)
				}
				if !(a.Required || e.required || inGroup) {
					part = "[" + part + "]"
				}
			}
			parts = append(parts, part)
		}
		if inGroup {
			if e.required {
				parts[start] = "(" + parts[start]
			} else {
				parts[start] = "[" + parts[start]
			}
			for j := start; j < len(parts)-1; j++ {
				parts[j] += " |"
			}
			if e.required {
				parts[len(parts)-1] += ")"
			} else {
				parts[len(parts)-1] += "]"
			}
		}
	}
	if posStart < 0 {
		posStart = len(parts)
	}
	return parts, posStart
}

func (f *formatter) actionFormatUsage(a *Action) string {
	if a.Kind == "BooleanOptionalAction" {
		return strings.Join(a.OptionStrings, " | ")
	}
	return a.OptionStrings[0]
}

func (f *formatter) formatText(text string) string {
	if strings.Contains(text, "%(prog)") {
		text = pyPercentProg(text, f.prog)
	}
	tw := f.width - f.currentIndent
	if tw < 11 {
		tw = 11
	}
	indent := strings.Repeat(" ", f.currentIndent)
	return f.fillText(text, tw, indent) + "\n\n"
}

func (f *formatter) fillText(text string, width int, indent string) string {
	if f.raw {
		var b strings.Builder
		for _, line := range splitLinesKeepEnds(text) {
			b.WriteString(indent + line)
		}
		return b.String()
	}
	text = pyStrip(collapseWS(text))
	return textwrapFill(text, width, indent, indent)
}

func splitLinesKeepEnds(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, s[start:i+1])
			start = i + 1
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

func (f *formatter) splitLines(text string, width int) []string {
	text = pyStrip(collapseWS(text))
	return textwrapWrap(text, width, "", "")
}

func (f *formatter) formatAction(a *Action) string {
	helpPosition := f.actionMaxLength + 2
	if f.maxHelpPosition < helpPosition {
		helpPosition = f.maxHelpPosition
	}
	helpWidth := f.width - helpPosition
	if helpWidth < 11 {
		helpWidth = 11
	}
	actionWidth := helpPosition - f.currentIndent - 2
	header := f.actionInvocation(a)
	indentFirst := 0
	hasHelp := a.Help.Set && !a.Help.Suppress && a.Help.S != ""
	if !hasHelp {
		header = strings.Repeat(" ", f.currentIndent) + header + "\n"
	} else if rlen(header) <= actionWidth {
		pad := actionWidth - rlen(header)
		header = strings.Repeat(" ", f.currentIndent) + header + strings.Repeat(" ", pad) + "  "
		indentFirst = 0
	} else {
		header = strings.Repeat(" ", f.currentIndent) + header + "\n"
		indentFirst = helpPosition
	}
	parts := []string{header}
	if hasHelp && pyStrip(a.Help.S) != "" {
		helpText := f.expandHelp(a)
		if helpText != "" {
			lines := f.splitLines(helpText, helpWidth)
			parts = append(parts, strings.Repeat(" ", indentFirst)+lines[0]+"\n")
			for _, l := range lines[1:] {
				parts = append(parts, strings.Repeat(" ", helpPosition)+l+"\n")
			}
		}
	} else if !strings.HasSuffix(header, "\n") {
		parts = append(parts, "\n")
	}
	if subs := f.subactions(a); len(subs) > 0 {
		f.indent()
		for _, sa := range subs {
			parts = append(parts, f.formatAction(sa))
		}
		f.dedent()
	}
	return strings.Join(parts, "")
}

func (f *formatter) actionInvocation(a *Action) string {
	if len(a.OptionStrings) == 0 {
		def := f.defaultMetavarPositional(a)
		return strings.Join(f.metavarFormatter(a, def, 1), " ")
	}
	if a.Nargs.Kind == "int" && a.Nargs.N == 0 {
		return strings.Join(a.OptionStrings, ", ")
	}
	def := f.defaultMetavarOptional(a)
	return strings.Join(a.OptionStrings, ", ") + " " + f.formatArgs(a, def)
}

func (f *formatter) metavarFormatter(a *Action, def string, n int) []string {
	var result string
	switch {
	case a.Metavar.Set && !a.Metavar.Suppress:
		result = a.Metavar.S
	case a.Choices != nil:
		result = "{" + strings.Join(a.Choices, ",") + "}"
	default:
		result = def
	}
	out := make([]string, n)
	for i := range out {
		out[i] = result
	}
	return out
}

func (f *formatter) formatArgs(a *Action, def string) string {
	mv := func(n int) []string { return f.metavarFormatter(a, def, n) }
	switch a.Nargs.Kind {
	case "none":
		return mv(1)[0]
	case "?":
		return "[" + mv(1)[0] + "]"
	case "*":
		m := mv(1)[0]
		return "[" + m + " ...]"
	case "+":
		m := mv(2)
		return m[0] + " [" + m[1] + " ...]"
	case "remainder":
		return "..."
	case "parser":
		return mv(1)[0] + " ..."
	case "suppress":
		return ""
	default:
		return strings.Join(mv(a.Nargs.N), " ")
	}
}

func (f *formatter) expandHelp(a *Action) string {
	h := a.Help.S
	if !strings.Contains(h, "%") {
		return h
	}
	params := map[string]string{"prog": f.prog, "dest": a.Dest, "default": pyStr(a.Default), "const": pyStr(a.Const), "required": pyStr(a.Required), "help": a.Help.S}
	if a.Type != nil {
		params["type"] = *a.Type
	} else {
		params["type"] = "None"
	}
	if a.Choices != nil {
		params["choices"] = strings.Join(a.Choices, ", ")
	}
	if a.Metavar.Set {
		params["metavar"] = a.Metavar.S
	} else {
		params["metavar"] = "None"
	}
	return pyPercentFormat(h, params)
}

// pyPercentFormat supports %% and %(name)s.
func pyPercentFormat(s string, params map[string]string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			b.WriteByte(s[i])
			continue
		}
		if i+1 < len(s) && s[i+1] == '%' {
			b.WriteByte('%')
			i++
			continue
		}
		if i+1 < len(s) && s[i+1] == '(' {
			end := strings.IndexByte(s[i:], ')')
			if end > 0 && i+end+1 < len(s) {
				name := s[i+2 : i+end]
				b.WriteString(params[name])
				i += end + 1
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// FormatUsage returns parser.format_usage().
func (p *Parser) FormatUsage() string {
	f := newFormatter(p.Prog, p.FormatterClass, 0)
	f.addUsage(p.Usage, p)
	return f.formatHelp()
}

// FormatHelp returns parser.format_help().
func (p *Parser) FormatHelp() string {
	f := newFormatter(p.Prog, p.FormatterClass, 0)
	f.addUsage(p.Usage, p)
	f.addText(p.Description)
	for _, g := range p.Groups {
		f.startSection(g.Title)
		f.addText(g.Description)
		for _, ai := range g.Actions {
			f.addArgument(p.Actions[ai])
		}
		f.endSection()
	}
	f.addText(p.Epilog)
	return f.formatHelp()
}

var _ = fmt.Sprintf
