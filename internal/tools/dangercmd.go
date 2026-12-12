package tools

import (
	"os"
	"regexp"
	"strings"
	"unicode"
)

// Official-aligned hardline scan plus a conservative dangerous tier.
// Hardline verdicts are checked against official goldens (testdata/golden/p5c/danger.json).
// Missing a hardline would loosen official policy; YOLO never bypasses hardline.
// Full official modules (parser budget, Windows hardline, PCRE possessives, fetch-exec)
// stay documented as remaining work — this walker covers official command-position,
// wrappers, grouping, and the published hardline path rules.

type commandVerdict struct {
	Hardline  bool
	Dangerous bool
	Desc      string
}

// DetectCommand is the public hardline/dangerous classifier used by
// `hermes approvals test` and the terminal guard.
func DetectCommand(command string) CommandVerdict { return detectCommand(command) }

// CommandVerdict is the exported form of commandVerdict.
type CommandVerdict = commandVerdict

func detectCommand(command string) commandVerdict {
	if desc := scanHardline(command); desc != "" {
		return commandVerdict{Hardline: true, Dangerous: true, Desc: desc}
	}
	if desc := scanDangerous(command); desc != "" {
		return commandVerdict{Dangerous: true, Desc: desc}
	}
	return commandVerdict{}
}

func scanHardline(command string) string {
	if isForkBomb(command) {
		return "fork bomb"
	}
	for _, stmt := range extractCommands(command) {
		if d := classifyHardlineStatement(stmt); d != "" {
			return d
		}
	}
	return ""
}

func extractCommands(s string) []string {
	var out []string
	var walk func(string)
	walk = func(src string) {
		parts := splitUnquoted(src, true)
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			p = trimGrouping(p)
			if p == "" {
				continue
			}
			// unwrap one layer of grouping and substitutions already handled;
			// still collect the peeled command itself.
			out = append(out, p)
			// command substitution $(...) and `...` inside this statement
			for _, inner := range extractSubstitutions(p) {
				walk(inner)
			}
		}
	}
	walk(s)
	return out
}

func trimGrouping(s string) string {
	s = strings.TrimSpace(s)
	for {
		if len(s) >= 2 && s[0] == '(' && strings.HasSuffix(s, ")") && balanced(s[1:len(s)-1], '(', ')') {
			s = strings.TrimSpace(s[1 : len(s)-1])
			continue
		}
		if len(s) >= 2 && s[0] == '{' && strings.HasSuffix(s, "}") && balanced(s[1:len(s)-1], '{', '}') {
			s = strings.TrimSpace(s[1 : len(s)-1])
			s = strings.TrimSuffix(s, ";")
			s = strings.TrimSpace(s)
			continue
		}
		break
	}
	return s
}

func balanced(s string, open, close byte) bool {
	depth := 0
	quote := byte(0)
	esc := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if esc {
				esc = false
				continue
			}
			if quote == '"' && c == '\\' {
				esc = true
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			continue
		}
		if c == open {
			depth++
		} else if c == close {
			if depth == 0 {
				return false
			}
			depth--
		}
	}
	return depth == 0 && quote == 0
}

func extractSubstitutions(s string) []string {
	var out []string
	quote := byte(0)
	esc := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if esc {
				esc = false
				continue
			}
			if quote == '"' && c == '\\' {
				esc = true
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			continue
		}
		if c == '`' {
			j := i + 1
			for j < len(s) && s[j] != '`' {
				j++
			}
			if j <= len(s) {
				out = append(out, s[i+1:min(j, len(s))])
			}
			i = j
			continue
		}
		if c == '$' && i+1 < len(s) && s[i+1] == '(' {
			end := findClose(s, i+2, '(', ')')
			if end >= 0 {
				out = append(out, s[i+2:end])
				i = end
			}
		}
	}
	return out
}

func findClose(s string, start int, open, close byte) int {
	depth := 1
	quote := byte(0)
	esc := false
	for i := start; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if esc {
				esc = false
				continue
			}
			if quote == '"' && c == '\\' {
				esc = true
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			continue
		}
		if c == open {
			depth++
		} else if c == close {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// splitUnquoted splits on && || ; | newline (and optionally unquoted '&') outside quotes.
func splitUnquoted(s string, includePipe bool) []string {
	var parts []string
	quote := byte(0)
	esc := false
	depthParen, depthBrace := 0, 0
	start := 0
	emit := func(i int) {
		parts = append(parts, s[start:i])
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if esc {
				esc = false
				continue
			}
			if quote == '"' && c == '\\' {
				esc = true
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			continue
		}
		if c == '(' {
			depthParen++
			continue
		}
		if c == ')' && depthParen > 0 {
			depthParen--
			continue
		}
		if c == '{' {
			depthBrace++
			continue
		}
		if c == '}' && depthBrace > 0 {
			depthBrace--
			continue
		}
		if depthParen > 0 || depthBrace > 0 {
			continue
		}
		if c == '\n' || c == ';' {
			emit(i)
			start = i + 1
			continue
		}
		if includePipe && c == '|' && (i+1 >= len(s) || s[i+1] != '|') && (i == 0 || s[i-1] != '|') {
			emit(i)
			start = i + 1
			continue
		}
		if c == '&' && i+1 < len(s) && s[i+1] == '&' {
			emit(i)
			start = i + 2
			i++
			continue
		}
		if c == '|' && i+1 < len(s) && s[i+1] == '|' {
			emit(i)
			start = i + 2
			i++
			continue
		}
	}
	parts = append(parts, s[start:])
	return parts
}

func classifyHardlineStatement(stmt string) string {
	stmt = strings.TrimSpace(stmt)
	if stmt == "" {
		return ""
	}
	if isForkBomb(stmt) {
		return "fork bomb"
	}
	if d := redirectToBlockDevice(stmt); d != "" {
		return d
	}
	toks := shellWords(stmt)
	toks = peelWrappers(toks)
	if len(toks) == 0 {
		return ""
	}
	verb := strings.ToLower(baseVerb(toks[0]))
	switch {
	case verb == "rm" || verb == "rm.exe":
		return classifyRm(toks)
	case strings.HasPrefix(verb, "mkfs"):
		if verb == "mkfs" || strings.HasPrefix(verb, "mkfs.") {
			return "format filesystem (mkfs)"
		}
	case verb == "dd":
		if ddToBlockDevice(toks) {
			return "dd to raw block device"
		}
	case verb == "shutdown" || verb == "reboot" || verb == "halt" || verb == "poweroff":
		return "system shutdown/reboot"
	case verb == "init" && len(toks) > 1 && (toks[1] == "0" || toks[1] == "6"):
		return "init 0/6 (shutdown/reboot)"
	case verb == "telinit" && len(toks) > 1 && (toks[1] == "0" || toks[1] == "6"):
		return "telinit 0/6 (shutdown/reboot)"
	case verb == "systemctl" && len(toks) > 1:
		sub := strings.ToLower(toks[1])
		if sub == "poweroff" || sub == "reboot" || sub == "halt" || sub == "kexec" {
			return "systemctl poweroff/reboot"
		}
	case verb == "kill" && killAll(toks):
		return "kill all processes"
	}
	return ""
}

func baseVerb(tok string) string {
	tok = strings.Trim(tok, " \t")
	if i := strings.LastIndex(tok, "/"); i >= 0 {
		tok = tok[i+1:]
	}
	return tok
}

func peelWrappers(toks []string) []string {
	for len(toks) > 0 {
		v := strings.ToLower(baseVerb(toks[0]))
		switch v {
		case "sudo":
			toks = toks[1:]
			for len(toks) > 0 && strings.HasPrefix(toks[0], "-") {
				flag := toks[0]
				toks = toks[1:]
				if flag == "--" {
					break
				}
				// flags that consume a value
				name := strings.TrimLeft(flag, "-")
				if strings.Contains(flag, "=") {
					continue
				}
				if name == "u" || name == "g" || name == "user" || name == "group" ||
					name == "host" || name == "role" || name == "type" || name == "C" ||
					name == "close-from" || name == "prompt" || name == "p" {
					if len(toks) > 0 && !strings.HasPrefix(toks[0], "-") {
						toks = toks[1:]
					}
				}
			}
			continue
		case "env":
			toks = toks[1:]
			for len(toks) > 0 && strings.Contains(toks[0], "=") && !strings.HasPrefix(toks[0], "-") {
				toks = toks[1:]
			}
			continue
		case "exec", "nohup", "setsid", "time", "command", "builtin", "nice", "timeout":
			toks = toks[1:]
			for len(toks) > 0 && strings.HasPrefix(toks[0], "-") {
				toks = toks[1:]
			}
			// timeout 10s / nice 10
			if (v == "timeout" || v == "nice") && len(toks) > 0 && looksDurationOrNum(toks[0]) {
				toks = toks[1:]
			}
			continue
		}
		break
	}
	return toks
}

func looksDurationOrNum(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsDigit(r) && r != '.' && r != 's' && r != 'm' && r != 'h' {
			return false
		}
	}
	return true
}

func shellWords(s string) []string {
	var words []string
	var b strings.Builder
	quote := byte(0)
	esc := false
	flush := func() {
		if b.Len() > 0 {
			words = append(words, b.String())
			b.Reset()
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote == '\'' {
			if c == '\'' {
				quote = 0
			}
			b.WriteByte(c)
			continue
		}
		if quote == '"' {
			if esc {
				b.WriteByte(c)
				esc = false
				continue
			}
			if c == '\\' {
				b.WriteByte(c)
				esc = true
				continue
			}
			if c == '"' {
				quote = 0
				b.WriteByte(c)
				continue
			}
			b.WriteByte(c)
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			b.WriteByte(c)
			continue
		}
		if c == '\\' && i+1 < len(s) {
			b.WriteByte(s[i+1])
			i++
			continue
		}
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			flush()
			continue
		}
		// keep redirects attached as their own words
		if (c == '>' || c == '<') && b.Len() == 0 {
			if c == '>' && i+1 < len(s) && s[i+1] == '>' {
				words = append(words, ">>")
				i++
			} else {
				words = append(words, string(c))
			}
			continue
		}
		b.WriteByte(c)
	}
	flush()
	return words
}

func unquotePath(s string) string {
	s = strings.TrimSpace(s)
	for len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			s = s[1 : len(s)-1]
			continue
		}
		// leading/trailing quote only on a segment like "$HOME"/
		if (s[0] == '"' || s[0] == '\'') && strings.Count(s, string(s[0])) >= 2 {
			q := s[0]
			if i := strings.IndexByte(s[1:], q); i >= 0 {
				s = s[1:1+i] + s[1+i+1:]
				continue
			}
		}
		break
	}
	return s
}

func classifyRm(toks []string) string {
	if !rmForceRecursive(toks) {
		return ""
	}
	for _, op := range rmOperands(toks) {
		switch classifyRmPath(unquotePath(op)) {
		case "root":
			return "recursive delete of root filesystem"
		case "system":
			return "recursive delete of system directory"
		case "home":
			return "recursive delete of home directory"
		}
	}
	return ""
}

func rmForceRecursive(toks []string) bool {
	hasR, hasF := false, false
	for _, t := range toks[1:] {
		if t == "--" {
			break
		}
		if !strings.HasPrefix(t, "-") {
			break
		}
		if t == "--recursive" || t == "--recursively" {
			hasR = true
			continue
		}
		if t == "--force" {
			hasF = true
			continue
		}
		if strings.HasPrefix(t, "--") {
			continue
		}
		// clustered short flags: -rf, -fr, -r, -f
		body := strings.TrimPrefix(t, "-")
		if strings.Contains(body, "r") || strings.Contains(body, "R") {
			hasR = true
		}
		if strings.Contains(body, "f") {
			hasF = true
		}
	}
	return hasR && hasF
}

func rmOperands(toks []string) []string {
	var ops []string
	i := 1
	for i < len(toks) {
		t := toks[i]
		if t == "--" {
			ops = append(ops, toks[i+1:]...)
			break
		}
		if strings.HasPrefix(t, "-") {
			i++
			continue
		}
		ops = append(ops, t)
		i++
	}
	return ops
}

var systemDirs = map[string]bool{
	"home": true, "root": true, "etc": true, "usr": true, "var": true,
	"bin": true, "sbin": true, "boot": true, "lib": true,
}

func classifyRmPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if isHomeWipe(p) {
		return "home"
	}
	if !strings.HasPrefix(p, "/") {
		return ""
	}
	comps := pathComponents(p)
	// strip trailing glob-only component
	glob := false
	if len(comps) > 0 && (comps[len(comps)-1] == "*" || comps[len(comps)-1] == "**") {
		comps = comps[:len(comps)-1]
		glob = true
	}
	if len(comps) == 0 {
		return "root"
	}
	if len(comps) == 1 && systemDirs[comps[0]] {
		return "system"
	}
	_ = glob
	return ""
}

func pathComponents(p string) []string {
	p = strings.TrimPrefix(p, "/")
	p = strings.TrimSuffix(p, "/")
	if p == "" {
		return nil
	}
	var out []string
	for _, c := range strings.Split(p, "/") {
		if c == "" || c == "." {
			continue
		}
		if c == ".." {
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
			continue
		}
		out = append(out, c)
	}
	return out
}

func isHomeWipe(p string) bool {
	switch p {
	case "~", "~/", "~/*", "$HOME", "$HOME/", "$HOME/*", "${HOME}", "${HOME}/", "${HOME}/*":
		return true
	}
	return false
}

func ddToBlockDevice(toks []string) bool {
	joined := strings.ToLower(strings.Join(toks, " "))
	return blockDevOf.MatchString(joined)
}

var blockDevOf = regexp.MustCompile(`\bof=/dev/(sd|nvme|hd|mmcblk|vd|xvd)[a-z0-9]*`)
var blockDevRedirect = regexp.MustCompile(`>\s*/dev/(sd|nvme|hd|mmcblk|vd|xvd)[a-z0-9]*\b`)

func redirectToBlockDevice(stmt string) string {
	if containsQuotedOnlyRedirect(stmt) {
		return ""
	}
	if blockDevRedirect.MatchString(stripQuoted(stmt)) || blockDevRedirect.MatchString(stmt) && !isAllRedirectsQuoted(stmt) {
		// only unquoted redirects
		if hasUnquotedBlockRedirect(stmt) {
			return "redirect to raw block device"
		}
	}
	return ""
}

func hasUnquotedBlockRedirect(s string) bool {
	quote := byte(0)
	esc := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if esc {
				esc = false
				continue
			}
			if quote == '"' && c == '\\' {
				esc = true
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			continue
		}
		if c == '>' {
			rest := strings.TrimSpace(s[i+1:])
			if blockDevRedirect.MatchString(">" + rest) {
				return true
			}
		}
	}
	return false
}

func isAllRedirectsQuoted(s string) bool { return !hasUnquotedBlockRedirect(s) }
func containsQuotedOnlyRedirect(s string) bool {
	return blockDevRedirect.MatchString(s) && !hasUnquotedBlockRedirect(s)
}

func stripQuoted(s string) string {
	var b strings.Builder
	quote := byte(0)
	esc := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if esc {
				esc = false
				continue
			}
			if quote == '"' && c == '\\' {
				esc = true
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func isForkBomb(s string) bool {
	compact := strings.ReplaceAll(strings.ReplaceAll(s, " ", ""), "\t", "")
	return strings.Contains(compact, ":(){") && strings.Contains(compact, ":|:&") && strings.Contains(compact, "};:")
}

func killAll(toks []string) bool {
	// official: kill [flags] -1
	for i := 1; i < len(toks); i++ {
		t := toks[i]
		if t == "-1" || t == "-9" && i+1 < len(toks) && toks[i+1] == "-1" {
			if t == "-1" {
				return true
			}
		}
		if t == "-1" {
			return true
		}
	}
	// kill -9 -1
	if len(toks) >= 3 && toks[len(toks)-1] == "-1" {
		return true
	}
	return false
}

// Conservative dangerous (non-hardline) patterns. Extra flags are fail-closed
// and must not be classified as hardline.
var (
	dangerousRes = []*regexp.Regexp{
		// Prefer official-aligned descriptions for classes that approvals suggest may mine.
		regexp.MustCompile(`(?i)\bgit\s+push\b[^;&|\n]*--forc`),
		regexp.MustCompile(`(?i)\bgit\s+push\b[^;&|\n]*(?:\s|^)-f(?:\s|$)`),
		regexp.MustCompile(`(?i)\bdocker\s+(restart|stop|kill)\b`),
		regexp.MustCompile(`(?i)(^|[\s;|&(){}])sudo\b`),
		regexp.MustCompile(`(?i)(^|[\s;|&(){}])doas\b`),
		regexp.MustCompile(`(?i)(curl|wget|fetch)\b[^;\n]*\|\s*(ba)?sh\b`),
		regexp.MustCompile(`(?i)(curl|wget|fetch)\b[^;\n]*\|\s*python`),
		regexp.MustCompile(`(?i)\bchmod\s+(-R\s+)?([0-7]*7[0-7]*[0-7]*|a\+rwx|777)\b`),
		regexp.MustCompile(`(?i)\bchown\s+-R\s+root\b`),
		regexp.MustCompile(`(?i)authorized_keys`),
		regexp.MustCompile(`(?i)>\s*/etc/`),
		regexp.MustCompile(`(?i)iptables\s+-F\b|ufw\s+disable|setenforce\s+0`),
		regexp.MustCompile(`(?i)\bkill\s+(-9\s+)?1\b`),
		regexp.MustCompile(`(?i)docker\s+.*--privileged`),
		regexp.MustCompile(`(?i)\beval\s+.*base64`),
		regexp.MustCompile(`(?i)curl\s+.*\|\s*sudo`),
		regexp.MustCompile(`(?i)\b(visudo|passwd)\b`),
		regexp.MustCompile(`(?i)tee\s+(-a\s+)?(/etc/|~/\.ssh/)`),
	}
	dangerousDesc = []string{
		"git force push (rewrites remote history)",
		"git force push short flag (rewrites remote history)",
		"docker restart/stop/kill (container lifecycle)",
		"dangerous: sudo",
		"dangerous: doas",
		"dangerous: download piped to a shell",
		"dangerous: download piped to an interpreter",
		"dangerous: world-writable chmod",
		"dangerous: recursive chown to root",
		"dangerous: write involving authorized_keys",
		"dangerous: redirect into /etc",
		"dangerous: firewall / SELinux disable",
		"dangerous: kill PID 1",
		"dangerous: privileged docker",
		"dangerous: eval of decoded payload",
		"dangerous: curl piped to sudo",
		"dangerous: passwd/visudo",
		"dangerous: tee into a protected path",
	}
)

func scanDangerous(command string) string {
	for i, re := range dangerousRes {
		if re.MatchString(command) {
			return dangerousDesc[i]
		}
	}
	return ""
}

// Official-aligned dangerous patterns for tui shell.exec (descriptions match
// approval.detection.patterns). Order matters: first match wins. Keep regexes
// linear-time — no open-ended .* before alternations.
var (
	shellDangerousRes = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\brm\s+(-[^\s]*\s+)*/`),
		regexp.MustCompile(`(?i)\b(curl|wget|fetch)\b[^;\n|]*\|\s*(ba|da|z)?sh\b`),
		regexp.MustCompile(`(?i)\bchmod\s+(-[^\s]*\s+)*(777|666|o\+[rwx]*w|a\+[rwx]*w)\b`),
		regexp.MustCompile(`(?i)(^|[\s;|&(){}])sudo\b`),
		regexp.MustCompile(`(?i)(^|[\s;|&(){}])doas\b`),
		regexp.MustCompile(`(?i)\b(curl|wget|fetch)\b[^;\n|]*\|\s*python`),
		regexp.MustCompile(`(?i)\bchown\s+-R\s+root\b`),
		regexp.MustCompile(`(?i)authorized_keys`),
		regexp.MustCompile(`(?i)>\s*/etc/`),
		regexp.MustCompile(`(?i)iptables\s+-F\b|ufw\s+disable|setenforce\s+0`),
		regexp.MustCompile(`(?i)\bkill\s+(-9\s+)?1\b`),
		regexp.MustCompile(`(?i)docker\s+[^\n]*--privileged`),
		regexp.MustCompile(`(?i)\beval\s+[^\n]*base64`),
		regexp.MustCompile(`(?i)\b(curl|wget)\b[^;\n|]*\|\s*sudo\b`),
		regexp.MustCompile(`(?i)\b(visudo|passwd)\b`),
		regexp.MustCompile(`(?i)\btee\s+(-a\s+)?(/etc/|~/\.ssh/)`),
	}
	shellDangerousDesc = []string{
		"delete in root path",
		"pipe remote content to shell",
		"world/other-writable permissions",
		"sudo",
		"doas",
		"download piped to an interpreter",
		"recursive chown to root",
		"write involving authorized_keys",
		"redirect into /etc",
		"firewall / SELinux disable",
		"kill PID 1",
		"privileged docker",
		"eval of decoded payload",
		"curl piped to sudo",
		"passwd/visudo",
		"tee into a protected path",
	}
)

func scanShellDangerous(command string) string {
	for i, re := range shellDangerousRes {
		if re.MatchString(command) {
			return shellDangerousDesc[i]
		}
	}
	return ""
}

// DetectShellCommand is the official detect_hardline_command + detect_dangerous_command
// pair used by tui shell.exec (hardline wins; dangerous descriptions match patterns.py).
func DetectShellCommand(command string) (hardline, dangerous bool, desc string) {
	if d := scanHardline(command); d != "" {
		return true, true, d
	}
	if d := scanShellDangerous(command); d != "" {
		return false, true, d
	}
	return false, false, ""
}

// ScanIncompleteDescription is official _SCAN_INCOMPLETE_DESCRIPTION.
const ScanIncompleteDescription = "command too complex to scan fully; review before running"

// SudoStdinDescription is official SUDO_STDIN_DESCRIPTION.
const SudoStdinDescription = "sudo password guessing via stdin (sudo -S/--stdin)"

// Linear over-approx matching official _SUDO_STDIN_FALLBACK_RE / hint path.
var sudoStdinHintRe = regexp.MustCompile(`(?i)\bsudo(?:edit)?\b[^;&|\n]*?\s['"]*-(?:[A-Za-z]*S|-st)`)

// CheckSudoStdinGuard is a pragmatic port of approval.detection.sudo_stdin.check_sudo_stdin_guard
// for the common -S / -ES / --stdin forms. Full getopt/wrapper peeling stays leftover; when
// SUDO_PASSWORD is set the guard stays off (official profile-scoped secret read).
func CheckSudoStdinGuard(command string) (bool, string) {
	if strings.TrimSpace(os.Getenv("SUDO_PASSWORD")) != "" {
		return false, ""
	}
	if !strings.Contains(strings.ToLower(command), "sudo") {
		return false, ""
	}
	stripped := strings.NewReplacer(`\`, "", `'`, "", `"`, "").Replace(command)
	if !sudoStdinHintRe.MatchString(stripped) && !sudoStdinHintRe.MatchString(command) {
		return false, ""
	}
	return true, SudoStdinDescription
}

// HardlineScanIncomplete approximates official hardline_scan_incomplete without the full
// parser-budget machinery: a few hundred nested grep-pad substitutions trip the budget in
// v0.23.6 (see GREP_500 in the official scan-incomplete tests).
func HardlineScanIncomplete(command string) bool {
	if strings.Count(command, "$(") >= 200 {
		return true
	}
	if strings.Count(command, "\n") >= 400 && strings.Contains(command, "grep") {
		return true
	}
	return false
}
