package argparse

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Namespace holds parsed values keyed by dest.
type Namespace map[string]any

// ExitError is argparse's SystemExit: output already formatted, exit code set.
type ExitError struct {
	Code   int
	Stdout string
	Stderr string
}

func (e *ExitError) Error() string { return fmt.Sprintf("exit %d: %s%s", e.Code, e.Stdout, e.Stderr) }

type argumentError struct {
	action *Action
	msg    string
}

func (e *argumentError) Error() string {
	if e.action != nil {
		if name := actionName(e.action); name != "" {
			return fmt.Sprintf("argument %s: %s", name, e.msg)
		}
	}
	return e.msg
}

func actionName(a *Action) string {
	switch {
	case len(a.OptionStrings) > 0:
		return strings.Join(a.OptionStrings, "/")
	case a.Metavar.Set && !a.Metavar.Suppress:
		return a.Metavar.S
	case a.Dest != "" && a.Dest != SuppressStr:
		return a.Dest
	case len(a.Choices) > 0:
		return "{" + strings.Join(a.Choices, ",") + "}"
	}
	return ""
}

func (p *Parser) errorExit(msg string) *ExitError {
	if p.JSONVerb != nil && *p.JSONVerb != "" {
		// _GatewayCommandParser.error
		return &ExitError{Code: 2, Stdout: `{"endpoint":null,"reason_code":"invalid_invocation","state":"inaccessible"}` + "\n", Stderr: "gateway " + *p.JSONVerb + ": invalid invocation\n"}
	}
	return &ExitError{Code: 2, Stderr: p.FormatUsage() + fmt.Sprintf("%s: error: %s\n", p.Prog, msg)}
}

const unrecognizedKey = "\x00unrecognized"

// Parse mimics parser.parse_args(args). On success the returned namespace holds
// the values; on --help/errors an *ExitError is returned.
func (p *Parser) Parse(args []string) (Namespace, *ExitError) {
	ns, extras, ee := p.parseKnown(args, nil)
	if ee != nil {
		return nil, ee
	}
	if len(extras) > 0 {
		return nil, p.errorExit("unrecognized arguments: " + strings.Join(extras, " "))
	}
	return ns, nil
}

func normalize(v any) any {
	switch x := v.(type) {
	case float64:
		if x == float64(int64(x)) {
			return int64(x)
		}
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = normalize(e)
		}
		return out
	}
	return v
}

func (p *Parser) parseKnown(args []string, ns Namespace) (Namespace, []string, *ExitError) {
	if ns == nil {
		ns = Namespace{}
	}
	for _, a := range p.Actions {
		if a.Dest != SuppressStr && !isSuppressValue(a.Default) {
			if _, ok := ns[a.Dest]; !ok {
				ns[a.Dest] = normalize(a.Default)
			}
		}
	}
	for k, v := range p.Defaults {
		if _, ok := ns[k]; !ok {
			ns[k] = normalize(v)
		}
	}
	extras, err := p.parseKnownArgs(args, ns)
	if err != nil {
		switch e := err.(type) {
		case *ExitError:
			return nil, nil, e
		case *argumentError:
			return nil, nil, p.errorExit(e.Error())
		default:
			return nil, nil, p.errorExit(err.Error())
		}
	}
	if u, ok := ns[unrecognizedKey].([]string); ok {
		extras = append(extras, u...)
		delete(ns, unrecognizedKey)
	}
	if p.JSONVerb != nil && *p.JSONVerb != "" && len(extras) > 0 {
		return nil, nil, p.errorExit("unknown arguments")
	}
	return ns, extras, nil
}

type optTuple struct {
	action *Action
	optStr string
	sep    *string
	arg    *string
}

var negNumber = regexp.MustCompile(`^-\d+$|^-\d*\.\d+$`)

func (p *Parser) parseOptional(s string) ([]optTuple, error) {
	if s == "" {
		return nil, nil
	}
	if !strings.ContainsRune(p.PrefixChars, rune(s[0])) {
		return nil, nil
	}
	if a, ok := p.optionActions[s]; ok {
		return []optTuple{{a, s, nil, nil}}, nil
	}
	if len(s) == 1 {
		return nil, nil
	}
	if i := strings.IndexByte(s, '='); i >= 0 {
		if a, ok := p.optionActions[s[:i]]; ok {
			sep, arg := "=", s[i+1:]
			return []optTuple{{a, s[:i], &sep, &arg}}, nil
		}
	}
	tuples, err := p.optionTuples(s)
	if err != nil {
		return nil, err
	}
	if len(tuples) > 0 {
		return tuples, nil
	}
	if negNumber.MatchString(s) {
		return nil, nil // no option strings look like negative numbers in hermes
	}
	if strings.Contains(s, " ") {
		return nil, nil
	}
	return []optTuple{{nil, s, nil, nil}}, nil
}

func (p *Parser) optionTuples(s string) ([]optTuple, error) {
	var res []optTuple
	chars := p.PrefixChars
	in := func(b byte) bool { return strings.IndexByte(chars, b) >= 0 }
	rs := []rune(s)
	if len(rs) < 2 {
		return nil, &argumentError{msg: "unexpected option string: " + s}
	}
	first, second := s[0], string(rs[1])
	secondIn := strings.Contains(chars, second)
	switch {
	case in(first) && secondIn:
		if p.AllowAbbrev {
			prefix, sep, arg := s, (*string)(nil), (*string)(nil)
			if i := strings.IndexByte(s, '='); i >= 0 {
				prefix = s[:i]
				sp, ar := "=", s[i+1:]
				sep, arg = &sp, &ar
			}
			for _, o := range p.optionOrder {
				if strings.HasPrefix(o, prefix) {
					res = append(res, optTuple{p.optionActions[o], o, sep, arg})
				}
			}
		}
	case in(first) && !secondIn:
		prefix, sep, arg := s, (*string)(nil), (*string)(nil)
		if i := strings.IndexByte(s, '='); i >= 0 {
			prefix = s[:i]
			sp, ar := "=", s[i+1:]
			sep, arg = &sp, &ar
		}
		shortPrefix := string(rs[:2])
		shortExplicit := string(rs[2:])
		for _, o := range p.optionOrder {
			if o == shortPrefix {
				empty := ""
				res = append(res, optTuple{p.optionActions[o], o, &empty, &shortExplicit})
			} else if p.AllowAbbrev && strings.HasPrefix(o, prefix) {
				res = append(res, optTuple{p.optionActions[o], o, sep, arg})
			}
		}
	default:
		return nil, &argumentError{msg: "unexpected option string: " + s}
	}
	return res, nil
}

func nargsPattern(a *Action) string {
	opt := len(a.OptionStrings) > 0
	pick := func(o, p string) string {
		if opt {
			return o
		}
		return p
	}
	switch a.Nargs.Kind {
	case "none":
		return pick("([A])", "(-*A-*)")
	case "?":
		return pick("(A?)", "(-*A?-*)")
	case "*":
		return pick("(A*)", "(-*[A-]*)")
	case "+":
		return pick("(A+)", "(-*A[A-]*)")
	case "remainder":
		return pick("([AO]*)", "(.*)")
	case "parser":
		return pick("(A[AO]*)", "(-*A[-AO]*)")
	case "suppress":
		return pick("()", "(-*)")
	default:
		n := a.Nargs.N
		if opt {
			return fmt.Sprintf("([AO]{%d})", n)
		}
		return fmt.Sprintf("((?:-*A){%d}-*)", n)
	}
}

func reMatchPrefix(pattern, s string) []int {
	re := regexp.MustCompile("^(?s:" + pattern + ")")
	return re.FindStringSubmatchIndex(s)
}

func (p *Parser) matchArgument(a *Action, pat string) (int, error) {
	m := reMatchPrefix(nargsPattern(a), pat)
	if m == nil {
		var msg string
		switch a.Nargs.Kind {
		case "none":
			msg = "expected one argument"
		case "?":
			msg = "expected at most one argument"
		case "+":
			msg = "expected at least one argument"
		default:
			if a.Nargs.N == 1 {
				msg = "expected 1 argument"
			} else {
				msg = fmt.Sprintf("expected %d arguments", a.Nargs.N)
			}
		}
		return 0, &argumentError{a, msg}
	}
	return m[3] - m[2], nil
}

func (p *Parser) matchArgumentsPartial(actions []*Action, pat string) []int {
	for i := len(actions); i > 0; i-- {
		var sb strings.Builder
		for _, a := range actions[:i] {
			sb.WriteString(nargsPattern(a))
		}
		m := reMatchPrefix(sb.String(), pat)
		if m != nil {
			var result []int
			for g := 1; 2*g+1 < len(m); g++ {
				result = append(result, m[2*g+1]-m[2*g])
			}
			if m[1] < len(pat) && pat[m[1]] == 'O' {
				for len(result) > 0 && result[len(result)-1] == 0 {
					result = result[:len(result)-1]
				}
			}
			return result
		}
	}
	return nil
}

func (p *Parser) parseKnownArgs(argStrings []string, ns Namespace) ([]string, error) {
	// mutex conflicts
	conflicts := map[*Action][]*Action{}
	for _, g := range p.Mutex {
		for i, ai := range g.Actions {
			a := p.Actions[ai]
			for j, aj := range g.Actions {
				if i != j {
					conflicts[a] = append(conflicts[a], p.Actions[aj])
				}
			}
		}
	}
	optionIdx := map[int][]optTuple{}
	var pat strings.Builder
	for i := 0; i < len(argStrings); i++ {
		s := argStrings[i]
		if s == "--" {
			pat.WriteByte('-')
			for i++; i < len(argStrings); i++ {
				pat.WriteByte('A')
			}
			break
		}
		tuples, err := p.parseOptional(s)
		if err != nil {
			return nil, err
		}
		if tuples == nil {
			pat.WriteByte('A')
		} else {
			optionIdx[i] = tuples
			pat.WriteByte('O')
		}
	}
	pattern := pat.String()

	seen := map[*Action]bool{}
	seenNonDefault := map[*Action]bool{}

	takeAction := func(a *Action, strs []string, optStr string) error {
		seen[a] = true
		vals, err := p.getValues(a, strs)
		if err != nil {
			return err
		}
		if len(a.OptionStrings) > 0 || len(strs) > 0 {
			seenNonDefault[a] = true
			for _, c := range conflicts[a] {
				if seenNonDefault[c] {
					return &argumentError{a, "not allowed with argument " + actionName(c)}
				}
			}
		}
		if vals.suppress {
			return nil
		}
		return p.invoke(a, ns, vals, optStr)
	}

	var extras []string
	positionals := p.positionals()

	consumeOptional := func(start int) (int, error) {
		tuples := optionIdx[start]
		if len(tuples) > 1 {
			var names []string
			for _, t := range tuples {
				names = append(names, t.optStr)
			}
			return 0, &argumentError{nil, fmt.Sprintf("ambiguous option: %s could match %s", argStrings[start], strings.Join(names, ", "))}
		}
		t := tuples[0]
		action, optStr, sep, explicit := t.action, t.optStr, t.sep, t.arg
		type at struct {
			a    *Action
			args []string
			opt  string
		}
		var actionTuples []at
		var stop int
		for {
			if action == nil {
				extras = append(extras, argStrings[start])
				return start + 1, nil
			}
			if explicit != nil {
				argCount, err := p.matchArgument(action, "A")
				if err != nil {
					return 0, err
				}
				chars := p.PrefixChars
				if argCount == 0 && !strings.ContainsRune(chars, rune(optStr[1])) && *explicit != "" {
					if (sep != nil && *sep != "") || strings.ContainsRune(chars, rune((*explicit)[0])) {
						return 0, &argumentError{action, "ignored explicit argument " + pyRepr(*explicit)}
					}
					actionTuples = append(actionTuples, at{action, nil, optStr})
					ch := string(optStr[0])
					optStr = ch + string([]rune(*explicit)[:1])
					if na, ok := p.optionActions[optStr]; ok {
						action = na
						rest := string([]rune(*explicit)[1:])
						if rest == "" {
							sep, explicit = nil, nil
						} else if rest[0] == '=' {
							e := "="
							sep = &e
							r2 := rest[1:]
							explicit = &r2
						} else {
							e := ""
							sep = &e
							explicit = &rest
						}
					} else {
						extras = append(extras, ch+*explicit)
						stop = start + 1
						break
					}
				} else if argCount == 1 {
					stop = start + 1
					actionTuples = append(actionTuples, at{action, []string{*explicit}, optStr})
					break
				} else {
					return 0, &argumentError{action, "ignored explicit argument " + pyRepr(*explicit)}
				}
			} else {
				s := start + 1
				n, err := p.matchArgument(action, pattern[s:])
				if err != nil {
					return 0, err
				}
				stop = s + n
				actionTuples = append(actionTuples, at{action, argStrings[s:stop], optStr})
				break
			}
		}
		for _, x := range actionTuples {
			if err := takeAction(x.a, x.args, x.opt); err != nil {
				return 0, err
			}
		}
		return stop, nil
	}

	consumePositionals := func(start int) (int, error) {
		counts := p.matchArgumentsPartial(positionals, pattern[start:])
		for i, c := range counts {
			a := positionals[i]
			args := append([]string(nil), argStrings[start:start+c]...)
			if a.Nargs.Kind == "parser" {
				if start < len(pattern) && pattern[start] == '-' {
					args = removeFirst(args, "--")
				}
			} else if a.Nargs.Kind != "remainder" {
				if strings.Contains(pattern[start:start+c], "-") {
					args = removeFirst(args, "--")
				}
			}
			start += c
			if err := takeAction(a, args, ""); err != nil {
				return 0, err
			}
		}
		positionals = positionals[len(counts):]
		return start, nil
	}

	maxOpt := -1
	for i := range optionIdx {
		if i > maxOpt {
			maxOpt = i
		}
	}
	start := 0
	for start <= maxOpt {
		next := start
		for next <= maxOpt {
			if _, ok := optionIdx[next]; ok {
				break
			}
			next++
		}
		if start != next {
			end, err := consumePositionals(start)
			if err != nil {
				return nil, err
			}
			if end > start {
				start = end
				continue
			}
			start = end
		}
		if _, ok := optionIdx[start]; !ok {
			extras = append(extras, argStrings[start:next]...)
			start = next
		}
		var err error
		start, err = consumeOptional(start)
		if err != nil {
			return nil, err
		}
	}
	stop, err := consumePositionals(start)
	if err != nil {
		return nil, err
	}
	extras = append(extras, argStrings[stop:]...)

	var required []string
	for _, a := range p.Actions {
		if !seen[a] {
			if a.Required {
				required = append(required, actionName(a))
			} else if s, ok := a.Default.(string); ok && s != SuppressStr {
				if cur, ok := ns[a.Dest].(string); ok && cur == s {
					v, err := p.getValue(a, s)
					if err != nil {
						return nil, err
					}
					ns[a.Dest] = v
				}
			}
		}
	}
	if len(required) > 0 {
		return nil, &argumentError{nil, "the following arguments are required: " + strings.Join(required, ", ")}
	}
	for _, g := range p.Mutex {
		if !g.Required {
			continue
		}
		ok := false
		var names []string
		for _, ai := range g.Actions {
			a := p.Actions[ai]
			if seenNonDefault[a] {
				ok = true
				break
			}
			if !a.Help.Suppress {
				names = append(names, actionName(a))
			}
		}
		if !ok {
			return nil, &argumentError{nil, "one of the arguments " + strings.Join(names, " ") + " is required"}
		}
	}
	return extras, nil
}

func removeFirst(s []string, v string) []string {
	for i, x := range s {
		if x == v {
			return append(s[:i:i], s[i+1:]...)
		}
	}
	return s
}

type values struct {
	suppress bool
	list     bool
	one      any
	many     []any
}

func (v values) asAny() any {
	if v.list {
		return v.many
	}
	return v.one
}

func (p *Parser) getValues(a *Action, strs []string) (values, error) {
	switch {
	case len(strs) == 0 && a.Nargs.Kind == "?":
		var val any
		if len(a.OptionStrings) > 0 {
			val = normalize(a.Const)
		} else {
			val = normalize(a.Default)
		}
		if s, ok := val.(string); ok && s != SuppressStr {
			v, err := p.getValue(a, s)
			if err != nil {
				return values{}, err
			}
			val = v
		}
		return values{one: val}, nil
	case len(strs) == 0 && a.Nargs.Kind == "*" && len(a.OptionStrings) == 0:
		if a.Default != nil {
			return values{one: normalize(a.Default)}, nil
		}
		return values{list: true, many: []any{}}, nil
	case len(strs) == 1 && (a.Nargs.Kind == "none" || a.Nargs.Kind == "?"):
		v, err := p.getValue(a, strs[0])
		if err != nil {
			return values{}, err
		}
		if err := p.checkValue(a, v); err != nil {
			return values{}, err
		}
		return values{one: v}, nil
	case a.Nargs.Kind == "remainder":
		out := []any{}
		for _, s := range strs {
			v, err := p.getValue(a, s)
			if err != nil {
				return values{}, err
			}
			out = append(out, v)
		}
		return values{list: true, many: out}, nil
	case a.Nargs.Kind == "parser":
		out := []any{}
		for _, s := range strs {
			v, err := p.getValue(a, s)
			if err != nil {
				return values{}, err
			}
			out = append(out, v)
		}
		if err := p.checkValue(a, out[0]); err != nil {
			return values{}, err
		}
		return values{list: true, many: out}, nil
	case a.Nargs.Kind == "suppress":
		return values{suppress: true}, nil
	default:
		out := []any{}
		for _, s := range strs {
			v, err := p.getValue(a, s)
			if err != nil {
				return values{}, err
			}
			out = append(out, v)
		}
		for _, v := range out {
			if err := p.checkValue(a, v); err != nil {
				return values{}, err
			}
		}
		return values{list: true, many: out}, nil
	}
}

func (p *Parser) checkValue(a *Action, v any) error {
	if a.Choices == nil {
		return nil
	}
	s := fmt.Sprint(v)
	if b, ok := v.(bool); ok {
		s = pyStr(b)
	}
	for _, c := range a.Choices {
		if c == s {
			return nil
		}
	}
	if a.isSubparsers() && p.ParserClass == "HermesArgumentParser" {
		return p.unknownCommand(a, s)
	}
	var cs []string
	for _, c := range a.Choices {
		cs = append(cs, pyRepr(c))
	}
	return &argumentError{a, fmt.Sprintf("invalid choice: %s (choose from %s)", pyRepr(s), strings.Join(cs, ", "))}
}

// CommandHint, when set, supplies plugin-install and moved-command hints
// (HermesArgumentParser._plugin_command_install_hint / _moved_command_hint).
var CommandHint func(prog, value string) (install, moved string)

// unknownCommand reproduces HermesArgumentParser._check_value's three-line error.
func (p *Parser) unknownCommand(a *Action, value string) error {
	lines := []string{fmt.Sprintf("%s: '%s' is not a `%s` command.", p.Prog, value, p.Prog)}
	var install, moved string
	if CommandHint != nil {
		install, moved = CommandHint(p.Prog, value)
	}
	if install != "" {
		lines = append(lines, fmt.Sprintf("The '%s' memory plugin is not installed. Install it with: %s", value, install))
	} else if moved != "" {
		lines = append(lines, moved)
	} else if close := getCloseMatches(value, a.Choices, 3, 0.6); len(close) > 0 {
		lines = append(lines, "Did you mean: "+strings.Join(close, ", ")+"?")
	}
	lines = append(lines, fmt.Sprintf("Run `%s --help` to see all commands.", p.Prog))
	return &ExitError{Code: 2, Stderr: strings.Join(lines, "\n") + "\n"}
}

var pyIntRe = regexp.MustCompile(`^[+-]?\d+(_\d+)*$`)

func pyInt(s string) (int64, bool) {
	t := strings.TrimSpace(s)
	if !pyIntRe.MatchString(t) {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.ReplaceAll(t, "_", ""), 10, 64)
	return n, err == nil
}

func (p *Parser) getValue(a *Action, s string) (any, error) {
	t := ""
	if a.Type != nil {
		t = *a.Type
	}
	bad := func() error {
		return &argumentError{a, fmt.Sprintf("invalid %s value: %s", t, pyRepr(s))}
	}
	switch t {
	case "", "str", "Path":
		return s, nil
	case "int":
		n, ok := pyInt(s)
		if !ok {
			return nil, bad()
		}
		return n, nil
	case "float":
		f, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(s), "_", ""), 64)
		if err != nil {
			return nil, bad()
		}
		return f, nil
	case "_catch_up_flag":
		if s != "on" && s != "off" {
			return nil, &argumentError{a, "use 'on' (run missed runs once) or 'off' (skip them)"}
		}
		return s == "on", nil
	case "_non_negative_keep":
		for _, r := range s {
			if r < '0' || r > '9' {
				return nil, &argumentError{a, "must be a non-negative integer (0 keeps everything)"}
			}
		}
		if s == "" {
			return nil, &argumentError{a, "must be a non-negative integer (0 keeps everything)"}
		}
		n, _ := pyInt(s)
		return n, nil
	case "_nonnegative_int":
		n, ok := pyInt(s)
		if !ok {
			return nil, &argumentError{a, "must be an integer"}
		}
		if n < 0 {
			return nil, &argumentError{a, "retention days must be >= 0 (0 disables that sweep)"}
		}
		return n, nil
	case "validate_name":
		reserved := map[string]bool{"con": true, "prn": true, "aux": true, "nul": true}
		for i := 1; i <= 9; i++ {
			reserved[fmt.Sprintf("com%d", i)] = true
			reserved[fmt.Sprintf("lpt%d", i)] = true
		}
		if !regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`).MatchString(s) || len(s) > 32 || reserved[s] {
			return nil, bad()
		}
		return s, nil
	}
	return s, nil
}

func (p *Parser) invoke(a *Action, ns Namespace, v values, optStr string) error {
	switch a.Kind {
	case "_StoreAction":
		ns[a.Dest] = v.asAny()
	case "_StoreTrueAction":
		ns[a.Dest] = true
	case "_StoreFalseAction":
		ns[a.Dest] = false
	case "_StoreConstAction":
		ns[a.Dest] = normalize(a.Const)
	case "_AppendAction":
		cur, _ := ns[a.Dest].([]any)
		cur = append(append([]any(nil), cur...), v.asAny())
		ns[a.Dest] = cur
	case "_CountAction":
		n, _ := ns[a.Dest].(int64)
		ns[a.Dest] = n + 1
	case "_HelpAction":
		return &ExitError{Code: 0, Stdout: p.FormatHelp()}
	case "_SubParsersAction":
		name, _ := v.many[0].(string)
		rest := make([]string, 0, len(v.many)-1)
		for _, x := range v.many[1:] {
			rest = append(rest, x.(string))
		}
		if a.Dest != SuppressStr {
			ns[a.Dest] = name
		}
		sp := a.Subparser(name)
		if sp == nil {
			return &argumentError{a, fmt.Sprintf("unknown parser %s (choices: %s)", pyRepr(name), strings.Join(a.MapOrder, ", "))}
		}
		sub, extras, ee := sp.parseKnown(rest, nil)
		if ee != nil {
			return ee
		}
		for k, val := range sub {
			ns[k] = val
		}
		if len(extras) > 0 {
			u, _ := ns[unrecognizedKey].([]string)
			ns[unrecognizedKey] = append(u, extras...)
		}
	default:
		return fmt.Errorf("argparse: unsupported action %s", a.Kind)
	}
	return nil
}
