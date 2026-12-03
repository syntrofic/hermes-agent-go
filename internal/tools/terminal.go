package tools

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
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

// Terminal runs a foreground local command with official timeout/workdir/danger guards.
func Terminal(args map[string]any, env Env) string {
	cmdVal, ok := args["command"]
	if !ok || cmdVal == nil {
		return terminalBlocked("Invalid command: expected string, got "+typeName(cmdVal), "error")
	}
	command, ok := cmdVal.(string)
	if !ok {
		return terminalBlocked("Invalid command: expected string, got "+typeName(cmdVal), "error")
	}
	background := argBool(args, "background", false)
	if argBool(args, "pty", false) {
		return terminalBlocked("pty=true is not implemented yet in hermes-agent-go; the command was NOT started.", "blocked")
	}
	timeout := argInt(args, "timeout", defaultTerminalTimeout)
	if timeout <= 0 {
		return terminalBlocked("Invalid timeout: must be a positive integer.", "error")
	}
	if timeout > foregroundMaxTimeout {
		return terminalBlocked(fmt.Sprintf(
			"Requested foreground timeout %ds exceeds the %ds cap, and promotion to a tracked background process is not implemented yet in hermes-agent-go. The command was NOT started. Use a timeout of at most %d seconds.",
			timeout, foregroundMaxTimeout, foregroundMaxTimeout), "blocked")
	}
	workdir := strings.TrimSpace(argString(args, "workdir", ""))
	if workdir != "" {
		if !filepath.IsAbs(workdir) {
			return terminalBlocked("workdir must be an absolute path.", "error")
		}
		if msg := validateWorkdir(workdir); msg != "" {
			return terminalBlocked(msg, "blocked")
		}
	}
	if msg := rejectInlineBackground(command); msg != "" {
		return terminalBlocked(msg, "blocked")
	}
	verdict := detectCommand(command)
	if verdict.Hardline {
		return terminalBlocked(
			"Command denied: "+verdict.Desc+". This pattern is never auto-approved, including under YOLO. Use the approval prompt to allow it, or rephrase the command.",
			"blocked")
	}
	if verdict.Dangerous && !env.YoloEnabled() {
		return terminalBlocked(
			"Command denied: "+verdict.Desc+". "+
				"requires approval but no interactive user or gateway is present to approve it. "+
				"Use the approval prompt to allow it, or rephrase the command.",
			"blocked")
	}
	cwd := workdir
	if cwd == "" {
		if env.State != nil && env.State.TermCWD != "" {
			cwd = env.State.TermCWD
		} else if env.Cwd != "" {
			cwd = env.Cwd
		}
	}
	if cwd != "" {
		if st, err := os.Stat(cwd); err != nil || !st.IsDir() {
			return terminalBlocked("workdir is not a directory: "+cwd, "error")
		}
	}
	extraEnv := env.state().termEnvCopy()
	if background {
		p, err := startBackground(command, cwd, env, extraEnv)
		if err != nil {
			return officialJSON(map[string]any{"output": "", "exit_code": 1, "error": "Failed to start background process: " + err.Error(), "status": "error"})
		}
		return officialJSON(map[string]any{
			"session_id": p.ID,
			"status":     "running",
			"background": true,
			"output":     "",
			"cwd":        cwd,
		})
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout)*time.Second)
	defer cancel()
	script := command + "\nprintf '\\n" + cwdMarkerPrefix + "%s\\n' \"$PWD\"\nprintf '" + envMarkerPrefix + "\\n'\ndeclare -px 2>/dev/null || true"
	shell, shellArgs := terminalShell(script)
	c := exec.CommandContext(ctx, shell, shellArgs...)
	c.Dir = cwd
	c.Env = mergeTermEnv(extraEnv)
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var stdout, stderr bytes.Buffer
	c.Stdout = &stdout
	c.Stderr = &stderr
	runErr := runWithGroupKill(ctx, c)
	if ctx.Err() == context.DeadlineExceeded {
		out, truncated := capOutput(mergeOut(stdout.Bytes(), stderr.Bytes()))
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
	out := mergeOut(stdout.Bytes(), stderr.Bytes())
	observed := cwd
	out, observedCWD, envBlock := splitTerminalTrailers(out)
	if observedCWD != "" && filepath.IsAbs(observedCWD) {
		observed = observedCWD
	}
	if envBlock != "" {
		env.state().setTermEnv(parseDeclareX(envBlock))
	}
	out, truncated := capOutput(out)
	exitCode := 0
	var errStr any
	if runErr != nil {
		if ee, ok := runErr.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		} else {
			exitCode = 1
			errStr = runErr.Error()
		}
	}
	if env.State != nil && observed != "" {
		env.State.TermCWD = observed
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

func runWithGroupKill(ctx context.Context, c *exec.Cmd) error {
	if err := c.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		if c.Process != nil {
			_ = syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
			_ = c.Process.Kill()
		}
		return <-done
	}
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

func rejectInlineBackground(command string) string {
	if shellLevelBackgroundRe.MatchString(command) || inlineBackgroundAmpRe.MatchString(command) || trailingBackgroundAmp.MatchString(command) {
		return "Blocked: starting a detached or shell-level background process from a foreground terminal call is not implemented in this slice; the command was NOT started."
	}
	return ""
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
	base := os.Environ()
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
