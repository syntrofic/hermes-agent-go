package tools

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
)

const (
	defaultTerminalTimeout = 180
	foregroundMaxTimeout   = 600
	terminalOutputMax      = 100_000
	cwdMarkerPrefix        = "HERMES_GO_CWD:"
	envMarkerPrefix        = "HERMES_GO_ENV:"
)

var workdirSafeASCII = map[rune]bool{}

func init() {
	for _, r := range `/\:_-.~ +@=,` {
		workdirSafeASCII[r] = true
	}
}

var (
	shellLevelBackgroundRe = regexp.MustCompile(`(?im)(?:^|[;&|]\s*|&&\s*|\|\|\s*|\$\(\s*)(?:nohup|disown|setsid)\b`)
	inlineBackgroundAmpRe  = regexp.MustCompile(`\s&\s`)
	trailingBackgroundAmp  = regexp.MustCompile(`\s&\s*(?:#.*)?$`)
)

// Terminal applies the same authorization checks before either execution path.
func Terminal(args map[string]any, env Env) string {
	opts, msg := terminalOptions(args)
	if msg != "" {
		return officialJSON(map[string]any{"error": msg})
	}
	cmdVal := args["command"]
	command, ok := cmdVal.(string)
	if !ok {
		return terminalError("Invalid command: expected string, got " + typeName(cmdVal))
	}
	if opts.timeout <= 0 {
		return officialJSON(map[string]any{"error": fmt.Sprintf("timeout must be a positive number of seconds (got %d).", opts.timeout)})
	}
	if msg := terminalFloor(command, env); msg != "" {
		return terminalBlocked(msg, "blocked")
	}
	if !opts.background {
		if stripped, ok := trailingAmpCommand(command); ok {
			command, opts.background, opts.auto = stripped, true, true
		} else if msg := rejectInlineBackground(command); msg != "" {
			return terminalError(msg)
		} else if args["timeout"] != nil && opts.timeout > opts.cap {
			opts.background, opts.promote, opts.notify = true, true, true
		}
	}
	timeout := opts.timeout
	workdir := strings.TrimSpace(argString(args, "workdir", ""))
	if workdir != "" {
		if !filepath.IsAbs(workdir) {
			return terminalBlocked("workdir must be an absolute path.", "error")
		}
		if msg := validateWorkdir(workdir); msg != "" {
			return terminalBlocked(msg, "blocked")
		}
	}
	verdict := detectCommand(command)
	if verdict.Hardline {
		return terminalBlocked(
			"Command denied: "+verdict.Desc+". This pattern is never auto-approved, including under YOLO. Use the approval prompt to allow it, or rephrase the command.",
			"blocked")
	}
	if verdict.Dangerous && !env.YoloEnabled() {
		if !approvalBypassed(env) && !approvedForSession(env, verdict.Desc) {
			choice, answered := requestApproval(env, verdict.Desc, "Command flagged as dangerous ("+verdict.Desc+")", command)
			if !approvalGranted(choice, answered) {
				if answered {
					return terminalBlocked("Command denied by user: "+verdict.Desc+". The user has NOT consented to this command.", "blocked")
				}
				return terminalBlocked(
					"Command denied: "+verdict.Desc+". "+
						"requires approval but no interactive user or gateway is present to approve it. "+
						"Use the approval prompt to allow it, or rephrase the command.",
					"blocked")
			}
		}
	}
	state := env.state()
	state.mu.Lock()
	cwd := state.TermCWD
	state.mu.Unlock()
	if cwd == "" {
		cwd = env.Cwd
	}
	if workdir != "" {
		cwd = workdir
	}
	if cwd != "" {
		if st, err := os.Stat(cwd); err != nil || !st.IsDir() {
			return terminalBlocked("workdir is not a directory: "+cwd, "error")
		}
	}
	extraEnv := state.termEnvCopy()
	if opts.background {
		return launchBackground(command, cwd, env, extraEnv, opts)
	}
	// Save the command status before the cwd/env trailer commands overwrite it.
	script := command + "\n__HERMES_GO_RC=$?\nprintf '\\n" + cwdMarkerPrefix + "%s\\n' \"$PWD\"\nprintf '" + envMarkerPrefix + "\\n'\ndeclare -px 2>/dev/null || true\nexit \"$__HERMES_GO_RC\""
	shell, shellArgs := terminalShell(script)
	r := proc.Run(context.Background(), proc.Cmd{
		Argv:    append([]string{shell}, shellArgs...),
		Dir:     cwd,
		Env:     mergeTermEnv(extraEnv),
		Timeout: time.Duration(timeout) * time.Second,
	})
	if r.TimedOut {
		out, truncated := capOutput(redact.SensitiveText(mergeOut(r.Stdout, r.Stderr), redact.Options{}))
		res := map[string]any{
			"output":    out,
			"exit_code": 124,
			"error":     fmt.Sprintf("Command timed out after %d seconds and was killed. The command did not complete.", timeout),
			"status":    "timeout",
		}
		if truncated {
			res["truncated"] = true
		}
		return officialJSON(res)
	}
	observed := cwd
	out, observedCWD, envBlock := splitTerminalTrailers(string(r.Stdout))
	out = redact.SensitiveText(mergeOut([]byte(out), r.Stderr), redact.Options{})
	if observedCWD != "" && filepath.IsAbs(observedCWD) {
		observed = observedCWD
	}
	if envBlock != "" {
		state.setTermEnv(parseDeclareX(envBlock))
	}
	out, truncated := capOutput(out)
	exitCode := toolExitCode(r.ExitCode)
	var errStr any
	if r.Err != nil && exitCode == 0 {
		exitCode = 1
		errStr = r.Err.Error()
	} else if r.Err != nil && exitCode != 0 {
		// non-zero exit from the child — keep exitCode, no separate error string (parity with ExitError path)
	}
	if workdir == "" && observed != "" {
		state.mu.Lock()
		state.TermCWD = observed
		state.mu.Unlock()
	}
	res := map[string]any{"output": out, "exit_code": exitCode, "error": errStr}
	if observed != "" {
		res["cwd"] = observed
	}
	if truncated {
		res["truncated"] = true
	}
	return officialJSON(res)
}

// toolExitCode maps proc's Python-style code (-signal) to the Go ExitCode() shape tools used before (-1 on signal).
func toolExitCode(code int) int {
	if code < 0 {
		return -1
	}
	return code
}

func terminalShell(script string) (string, []string) {
	if p, err := exec.LookPath("bash"); err == nil {
		return p, []string{"-lc", script}
	}
	return "/bin/sh", []string{"-c", script}
}

func mergeOut(stdout, stderr []byte) string {
	var b strings.Builder
	b.Write(stdout)
	if len(stderr) > 0 {
		if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
			b.WriteByte('\n')
		}
		b.Write(stderr)
	}
	return b.String()
}

func capOutput(s string) (string, bool) {
	if len(s) <= terminalOutputMax {
		return s, false
	}
	return s[:terminalOutputMax] + "\n...[truncated]", true
}

func validateWorkdir(workdir string) string {
	for _, r := range workdir {
		if r < 32 || r == 127 || !(unicode.IsLetter(r) || unicode.IsDigit(r) || workdirSafeASCII[r]) {
			return fmt.Sprintf("Blocked: workdir contains disallowed character %q. Use a simple filesystem path without shell metacharacters.", string(r))
		}
	}
	return ""
}

func terminalError(msg string) string {
	return officialJSON(map[string]any{"output": "", "exit_code": -1, "error": msg, "status": "error"})
}

func typeName(v any) string {
	if v == nil {
		return "None"
	}
	return fmt.Sprintf("%T", v)
}

func terminalBlocked(errorText, status string) string {
	return officialJSON(map[string]any{
		"output":    "",
		"exit_code": 1,
		"error":     errorText,
		"status":    status,
	})
}

var skipPersistKeys = map[string]bool{
	"PWD": true, "OLDPWD": true, "SHLVL": true, "_": true, "PPID": true,
	"BASH_FUNC": true,
}

func splitTerminalTrailers(out string) (body, cwd string, envBlock string) {
	markers := []string{cwdMarkerPrefix, envMarkerPrefix}
	cut := -1
	for _, m := range markers {
		if i := strings.LastIndex(out, "\n"+m); i >= 0 && (cut < 0 || i < cut) {
			cut = i
		} else if strings.HasPrefix(out, m) && (cut < 0 || 0 < cut) {
			cut = 0
		}
	}
	if cut < 0 {
		return out, "", ""
	}
	trailer := out
	if cut == 0 {
		body = ""
		trailer = out
	} else {
		body = strings.TrimSuffix(out[:cut], "\n")
		trailer = out[cut+1:]
	}
	for _, line := range strings.Split(trailer, "\n") {
		if strings.HasPrefix(line, cwdMarkerPrefix) {
			cwd = strings.TrimSpace(strings.TrimPrefix(line, cwdMarkerPrefix))
			continue
		}
		if strings.HasPrefix(line, envMarkerPrefix) {
			// remainder of trailer after this line is declare -px
			idx := strings.Index(trailer, envMarkerPrefix)
			rest := trailer[idx+len(envMarkerPrefix):]
			if strings.HasPrefix(rest, "\n") {
				rest = rest[1:]
			}
			envBlock = rest
			break
		}
	}
	return body, cwd, envBlock
}

func mergeTermEnv(extra []string) []string {
	// Official terminal_backends.local.build_subprocess_env (zero BuildOptions).
	base := proc.EnvList(proc.BuildSubprocessEnv(nil, proc.BuildOptions{}))
	if len(extra) == 0 {
		return base
	}
	idx := map[string]int{}
	for i, kv := range base {
		k, _, ok := strings.Cut(kv, "=")
		if ok {
			idx[k] = i
		}
	}
	out := append([]string(nil), base...)
	for _, kv := range extra {
		k, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if i, seen := idx[k]; seen {
			out[i] = kv
		} else {
			idx[k] = len(out)
			out = append(out, kv)
		}
	}
	return out
}

func parseDeclareX(block string) []string {
	var out []string
	for _, line := range strings.Split(block, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "declare -x ") {
			continue
		}
		rest := strings.TrimPrefix(line, "declare -x ")
		key, val, ok := strings.Cut(rest, "=")
		if !ok || key == "" || skipPersistKeys[key] || strings.HasPrefix(key, "HERMES_GO_") || strings.HasPrefix(key, "BASH_") {
			continue
		}
		val = strings.TrimSpace(val)
		if len(val) >= 2 && val[0] == '"' && val[len(val)-1] == '"' {
			if u, err := strconvUnquote(val); err == nil {
				val = u
			} else {
				val = val[1 : len(val)-1]
			}
		}
		out = append(out, key+"="+val)
	}
	return out
}

func strconvUnquote(s string) (string, error) {
	return strconv.Unquote(s)
}

func (s *SessionState) termEnvCopy() []string {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.TermEnv...)
}

func (s *SessionState) setTermEnv(env []string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.TermEnv = env
	s.mu.Unlock()
}
