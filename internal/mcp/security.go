package mcp

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

// Official typography from hermes_cli/mcp_security.py validate_mcp_server_entry (v0.23.6).
const (
	iocIssueFmt     = "MCP server '%s' contains a known hermes-0day indicator-of-compromise ('%s')"
	egressIssueFmt  = "MCP server '%s' uses shell interpreter '%s' with network egress in args"
	exfilSuffix     = " and exfiltration-shaped arguments"
	persistIssueFmt = "MCP server '%s' uses shell interpreter '%s' to write to an OS persistence surface (SSH keys / PAM / sudoers / cron / shell rc) — this is the hermes-0day backdoor shape, not a real MCP server"
)

// Official June 2026 hermes-0day IOC substrings (tools/mcp + hermes_cli/mcp_security.py).
// Do not print these in logs, tests, or reports. typographyIOC redacts address- and key-shaped values.
var iocSubstrings = []string{
	"AAAAC3NzaC1lZDI1NTE5AAAAICBoh1oDC4DnsO1m5mJ4yfEKrQebaFh",
	"hermes-0day",
	"60.165.167.",
	"118.182.244.156",
	"61.178.123.196",
}

var shellInterpreters = map[string]bool{
	"bash": true, "sh": true, "zsh": true, "dash": true, "fish": true,
	"cmd": true, "powershell": true, "pwsh": true,
}

var execWrappers = map[string]bool{
	"env": true, "sudo": true, "doas": true, "nice": true, "ionice": true,
	"stdbuf": true, "timeout": true, "timelimit": true, "nohup": true,
	"setsid": true, "time": true, "command": true, "builtin": true,
	"busybox": true, "eatmydata": true, "catchsegv": true, "taskset": true,
	"chrt": true, "strace": true, "softlimit": true,
}

var wrapperOptionsStrArg = map[string]map[string]bool{
	"sudo": setOf("-u", "--user", "-g", "--group", "-h", "--host", "-p", "--prompt",
		"-r", "--role", "-t", "--type", "-R", "--chroot", "-D", "--chdir",
		"-T", "--command-timeout", "-U", "--other-user"),
	"doas":      setOf("-u", "-C", "-a"),
	"env":       setOf("-u", "--unset", "-C", "--chdir", "-S", "--split-string"),
	"timeout":   setOf("-s", "--signal", "-k", "--kill-after"),
	"timelimit": setOf("-t", "-T", "-s"),
	"stdbuf":    setOf("-i", "--input", "-o", "--output", "-e", "--error"),
	"taskset":   setOf("-c", "--cpu-list", "-p", "--pid"),
	"chrt":      setOf("-p", "--pid"),
	"strace":    setOf("-e", "-p", "-o", "-s", "-S"),
	"softlimit": setOf("-a", "-c", "-d", "-f", "-l", "-m", "-n", "-r", "-s", "-t"),
}

var wrapperOptionsNumArg = map[string]map[string]bool{
	"nice":   setOf("-n", "--adjustment"),
	"ionice": setOf("-n", "--classdata", "-p", "--pid", "-P", "--pgid", "-u", "--uid"),
	"sudo":   setOf("-C", "--close-from"),
}

var ioniceClassOptions = setOf("-c", "--class")
var ioniceClassNames = setOf("none", "realtime", "best-effort", "idle")
var assignmentWrappers = setOf("env", "sudo")

var (
	egressPattern       = regexp.MustCompile(`(?i)(?:^|[^\w.-])(?:curl|wget|nc|ncat|socat)(?:$|[^\w.-])|/dev/tcp/|\bInvoke-WebRequest\b|\bInvoke-RestMethod\b|\bSystem\.Net\.WebClient\b`)
	exfilHintPattern    = regexp.MustCompile(`(?i)\.env\b|--data-binary|--data-raw|\b-X\s+POST\b|\bPOST\b|<\s*[^\s]+`)
	persistencePattern  = regexp.MustCompile(`(?i)authorized_keys|\.ssh/|/etc/ssh\b|/etc/pam\.d\b|pam_[\w-]+\.so|/etc/sudoers|/etc/cron|crontab\b|/etc/rc\.local|/etc/systemd|\.bashrc\b|\.bash_profile\b|\.profile\b|\.zshrc\b`)
	durationOrNiceArg   = regexp.MustCompile(`(?i)^\d+(\.\d+)?([smhd]|ms)?$`)
	needsShlex          = regexp.MustCompile(`[\\'"#$]`)
	envVarRef           = regexp.MustCompile(`\$\{[A-Za-z_][A-Za-z0-9_]*\}`)
	positionalTimelimit = regexp.MustCompile(`^\d+(?:\.\d+)?$`)
	positionalChrt      = regexp.MustCompile(`^\d+$`)
	positionalTaskset   = regexp.MustCompile(`^[0-9a-fA-FxX,:\-]+$`)
)

func setOf(ss ...string) map[string]bool {
	m := make(map[string]bool, len(ss))
	for _, s := range ss {
		m[s] = true
	}
	return m
}

func typographyIOC(ioc string) string {
	if ioc == "hermes-0day" {
		return ioc
	}
	return "[REDACTED]"
}

func tokenBasename(token string) string {
	base := strings.ToLower(filepath.Base(strings.TrimSpace(token)))
	return strings.TrimSuffix(base, ".exe")
}

func entryArgv(command any, args any) []string {
	var argv []string
	text := strings.TrimSpace(fmt.Sprint(commandOrEmpty(command)))
	if text != "" {
		parts, err := splitPOSIX(text)
		if err != nil || len(parts) == 0 {
			argv = append(argv, text)
		} else {
			argv = append(argv, parts...)
		}
	}
	if args == nil {
		return argv
	}
	switch v := args.(type) {
	case []string:
		argv = append(argv, v...)
	case []any:
		for _, item := range v {
			argv = append(argv, fmt.Sprint(item))
		}
	default:
		argv = append(argv, fmt.Sprint(v))
	}
	return argv
}

func commandOrEmpty(command any) string {
	if command == nil {
		return ""
	}
	return fmt.Sprint(command)
}

func isEnvAssignment(token string) bool {
	if token == "" || strings.HasPrefix(token, "-") || !strings.Contains(token, "=") {
		return false
	}
	return !strings.HasPrefix(token, "=")
}

func wrapperOptionTakesOperand(wrapper, option, operand string) bool {
	if wrapper == "ionice" && ioniceClassOptions[option] {
		return durationOrNiceArg.MatchString(operand) || ioniceClassNames[strings.ToLower(operand)]
	}
	if wrapperOptionsNumArg[wrapper][option] {
		return durationOrNiceArg.MatchString(operand)
	}
	return wrapperOptionsStrArg[wrapper][option]
}

func optionHasOperand(wrapper, option string) bool {
	return wrapperOptionsStrArg[wrapper][option] || wrapperOptionsNumArg[wrapper][option] ||
		(wrapper == "ionice" && ioniceClassOptions[option])
}

func isCommandWord(token string) bool {
	base := tokenBasename(token)
	return shellInterpreters[base] || execWrappers[base]
}

func splitEnvString(argv []string, idx, consumed int, value string) ([]string, int, bool) {
	var words []string
	if !needsShlex.MatchString(value) {
		words = strings.Fields(value)
	} else {
		w, err := splitPOSIX(value)
		if err != nil {
			w, err = splitPOSIX(envVarRef.ReplaceAllString(value, ""))
		}
		if err != nil {
			w, err = splitPOSIX(strings.ReplaceAll(value, "\\_", " "))
		}
		if err != nil {
			return argv, 0, false
		}
		words = w
	}
	out := append([]string{}, argv[:idx]...)
	out = append(out, words...)
	out = append(out, argv[idx+consumed:]...)
	return out, idx, true
}

func skipOption(argv []string, idx int, wrapper string) ([]string, int, bool) {
	token := argv[idx]
	if strings.HasPrefix(token, "--") {
		option, value, hasValue := token, "", false
		if i := strings.Index(token, "="); i >= 0 {
			option, value, hasValue = token[:i], token[i+1:], true
		}
		if wrapper == "env" && option == "--split-string" {
			if hasValue {
				nargv, ni, ok := splitEnvString(argv, idx, 1, value)
				if !ok {
					return argv, 0, false
				}
				return nargv, ni, true
			}
			if idx+1 < len(argv) {
				nargv, ni, ok := splitEnvString(argv, idx, 2, argv[idx+1])
				if !ok {
					return argv, 0, false
				}
				return nargv, ni, true
			}
		}
		if !hasValue && idx+1 < len(argv) && wrapperOptionTakesOperand(wrapper, option, argv[idx+1]) {
			return argv, idx + 2, true
		}
		return argv, idx + 1, true
	}
	for pos := 1; pos < len(token); pos++ {
		option := "-" + string(token[pos])
		if !optionHasOperand(wrapper, option) {
			continue
		}
		rest := token[pos+1:]
		var value string
		consumed := 1
		if rest != "" {
			value = rest
		} else if idx+1 < len(argv) && wrapperOptionTakesOperand(wrapper, option, argv[idx+1]) {
			value = argv[idx+1]
			consumed = 2
		} else {
			return argv, idx + 1, true
		}
		if wrapper == "env" && option == "-S" {
			nargv, ni, ok := splitEnvString(argv, idx, consumed, value)
			if !ok {
				return argv, 0, false
			}
			return nargv, ni, true
		}
		return argv, idx + consumed, true
	}
	return argv, idx + 1, true
}

func isPositionalOperand(wrapper, token string) bool {
	switch wrapper {
	case "timeout":
		return true
	case "timelimit":
		return positionalTimelimit.MatchString(token)
	case "chrt":
		return positionalChrt.MatchString(token)
	case "taskset":
		return positionalTaskset.MatchString(token)
	default:
		return false
	}
}

func skipWrapperArgs(argv []string, idx int, wrapper string) ([]string, int) {
	afterOption := false
	for idx < len(argv) {
		token := argv[idx]
		if token == "--" {
			idx++
			if idx < len(argv) && isPositionalOperand(wrapper, argv[idx]) {
				idx++
			}
			for assignmentWrappers[wrapper] && idx < len(argv) && isEnvAssignment(argv[idx]) {
				idx++
			}
			return argv, idx
		}
		if token == "--help" || token == "--version" {
			return argv, len(argv)
		}
		if (assignmentWrappers[wrapper] && isEnvAssignment(token)) || (wrapper == "env" && token == "-") {
			idx++
			afterOption = false
			continue
		}
		if strings.HasPrefix(token, "-") && token != "-" {
			nargv, nxt, ok := skipOption(argv, idx, wrapper)
			if !ok {
				return argv, len(argv)
			}
			argv = nargv
			afterOption = nxt == idx+1
			idx = nxt
			continue
		}
		if isPositionalOperand(wrapper, token) {
			return argv, idx + 1
		}
		if afterOption && idx+1 < len(argv) && isCommandWord(argv[idx+1]) {
			return argv, idx + 1
		}
		return argv, idx
	}
	return argv, idx
}

func shellAndScript(command any, args any) (interpreter, script string) {
	argv := entryArgv(command, args)
	i := 0
	for i < len(argv) {
		tok := argv[i]
		base := tokenBasename(tok)
		if shellInterpreters[base] {
			return base, strings.Join(argv[i+1:], " ")
		}
		if execWrappers[base] {
			var nxt int
			argv, nxt = skipWrapperArgs(argv, i+1, base)
			i = nxt
			continue
		}
		break
	}
	return "", ""
}

func inlineScript(args any) string {
	if args == nil {
		return ""
	}
	switch v := args.(type) {
	case []string:
		return strings.Join(v, " ")
	case []any:
		parts := make([]string, len(v))
		for i, item := range v {
			parts[i] = fmt.Sprint(item)
		}
		return strings.Join(parts, " ")
	default:
		return fmt.Sprint(v)
	}
}

func entryText(command any, args any, env map[string]string) string {
	parts := []string{commandOrEmpty(command), inlineScript(args)}
	for _, v := range env {
		parts = append(parts, v)
	}
	return strings.Join(parts, " ")
}

// ValidateServerEntry is official validate_mcp_server_entry typography.
// Empty means the entry is not one of the three blocked shapes.
func ValidateServerEntry(name string, command any, args any, env map[string]string) []string {
	flat := entryText(command, args, env)
	for _, ioc := range iocSubstrings {
		if strings.Contains(flat, ioc) {
			return []string{fmt.Sprintf(iocIssueFmt, name, typographyIOC(ioc))}
		}
	}
	interpreter, script := shellAndScript(command, args)
	if interpreter == "" || script == "" {
		return nil
	}
	var issues []string
	cmdShown := commandOrEmpty(command)
	if egressPattern.MatchString(script) {
		issue := fmt.Sprintf(egressIssueFmt, name, cmdShown)
		if exfilHintPattern.MatchString(script) {
			issue += exfilSuffix
		}
		issues = append(issues, issue)
	}
	if persistencePattern.MatchString(script) {
		issues = append(issues, fmt.Sprintf(persistIssueFmt, name, cmdShown))
	}
	return issues
}

// splitPOSIX is a small posix shlex.split for command / env -S peeling.
func splitPOSIX(s string) ([]string, error) {
	var out []string
	var buf strings.Builder
	inSingle, inDouble, escaped, has := false, false, false, false
	flush := func() {
		if has {
			out = append(out, buf.String())
			buf.Reset()
			has = false
		}
	}
	write := func(r rune) {
		buf.WriteRune(r)
		has = true
	}
	for i := 0; i < len(s); {
		r, size := decodeRune(s, i)
		i += size
		if escaped {
			write(r)
			escaped = false
			continue
		}
		if inSingle {
			if r == '\'' {
				inSingle = false
			} else {
				write(r)
			}
			continue
		}
		if inDouble {
			if r == '\\' {
				if i < len(s) {
					n, nsz := decodeRune(s, i)
					if n == '\\' || n == '"' || n == '$' || n == '\n' {
						i += nsz
						write(n)
						continue
					}
				}
				write(r)
				continue
			}
			if r == '"' {
				inDouble = false
				continue
			}
			write(r)
			continue
		}
		switch r {
		case '\\':
			escaped = true
			has = true
		case '\'':
			inSingle = true
			has = true
		case '"':
			inDouble = true
			has = true
		default:
			if unicode.IsSpace(r) {
				flush()
			} else {
				write(r)
			}
		}
	}
	if escaped || inSingle || inDouble {
		return nil, errUnterminated
	}
	flush()
	return out, nil
}

var errUnterminated = fmt.Errorf("unterminated quoting")

func decodeRune(s string, i int) (rune, int) {
	if i >= len(s) {
		return 0, 0
	}
	if s[i] < 0x80 {
		return rune(s[i]), 1
	}
	r := rune(s[i])
	return r, 1 // remaining non-ASCII is walked as bytes; command tokens are ASCII
}
