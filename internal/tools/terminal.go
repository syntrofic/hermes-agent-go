package tools

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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
	if argBool(args, "background", false) {
		return terminalBlocked("background=true is not implemented yet in hermes-agent-go; the command was NOT started. Re-run as a foreground command or wait for process_manage support.", "blocked")
	}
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
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout)*time.Second)
	defer cancel()
	script := command + "\nprintf '\\n" + cwdMarkerPrefix + "%s\\n' \"$PWD\""
	shell, shellArgs := terminalShell(script)
	c := exec.CommandContext(ctx, shell, shellArgs...)
	c.Dir = cwd
	c.Env = os.Environ()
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
	if i := strings.LastIndex(out, "\n"+cwdMarkerPrefix); i >= 0 {
		rest := out[i+1+len(cwdMarkerPrefix):]
		rest = strings.TrimSpace(strings.Split(rest, "\n")[0])
		if rest != "" && filepath.IsAbs(rest) {
			observed = rest
		}
		out = strings.TrimSuffix(out[:i], "\n")
	} else if strings.HasPrefix(out, cwdMarkerPrefix) {
		out = ""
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
