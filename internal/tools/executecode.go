package tools

import (
	"bytes"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	executeCodeTimeoutDefault = 300
	executeCodeMaxStdoutBytes = 50_000
	executeCodeEmptyError     = "No code provided. execute_code requires a non-empty 'code' " +
		"parameter containing Python source. To run shell commands, use terminal(command=...) instead."
)

// Test hook: production stays at the official 300s default.
var executeCodeTimeoutSeconds = executeCodeTimeoutDefault

var secretEnvSubstrings = []string{
	"KEY", "TOKEN", "SECRET", "PASSWORD", "CREDENTIAL", "PASSWD", "AUTH", "DSN",
	"WEBHOOK", "CREDS", "BEARER", "APIKEY", "COOKIE",
}

var safeEnvPrefixes = []string{
	"PATH", "HOME", "USER", "LANG", "LC_", "TERM", "TMPDIR", "TMP", "TEMP", "SHELL",
	"LOGNAME", "XDG_", "PYTHONPATH", "VIRTUAL_ENV", "CONDA",
}

var hermesChildAllowed = map[string]bool{
	"HERMES_HOME": true, "HERMES_PROFILE": true, "HERMES_CONFIG": true, "HERMES_ENV": true,
	"HERMES_DELEGATED_CHILD_CONTEXT": true,
}

func isSecretEnvName(name string) bool {
	u := strings.ToUpper(name)
	for _, s := range secretEnvSubstrings {
		if strings.Contains(u, s) {
			return true
		}
	}
	return false
}

func scrubExecuteCodeEnv(source []string, tmpdir, cwd, hermesHome string) []string {
	out := map[string]string{}
	for _, kv := range source {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if isSecretEnvName(k) {
			continue
		}
		allowed := hermesChildAllowed[k]
		if !allowed {
			for _, p := range safeEnvPrefixes {
				if k == p || strings.HasPrefix(k, p) {
					allowed = true
					break
				}
			}
		}
		if allowed {
			out[k] = v
		}
	}
	// Isolated temp locations; do not inherit a secret-bearing TMPDIR from the parent if we already dropped it.
	out["TMPDIR"] = tmpdir
	out["TMP"] = tmpdir
	out["TEMP"] = tmpdir
	out["PWD"] = cwd
	if hermesHome != "" && !isSecretEnvName("HERMES_HOME") {
		out["HERMES_HOME"] = hermesHome
	}
	// Prefer a clean Python environment; don't leak PYTHONHOME.
	delete(out, "PYTHONHOME")
	var env []string
	for k, v := range out {
		env = append(env, k+"="+v)
	}
	return env
}

func truncateExecuteStdout(text string) (string, map[string]any) {
	raw := []byte(text)
	total := len(raw)
	captured := total
	if captured > executeCodeMaxStdoutBytes {
		captured = executeCodeMaxStdoutBytes
	}
	meta := map[string]any{
		"stdout_truncated":      total > captured,
		"stdout_bytes_captured": captured,
		"stdout_bytes_total":    total,
		"stdout_bytes_omitted":  total - captured,
	}
	if total <= executeCodeMaxStdoutBytes {
		return string(raw), meta
	}
	head := int(float64(executeCodeMaxStdoutBytes) * 0.4)
	tail := executeCodeMaxStdoutBytes - head
	omitted := total - captured
	notice := "\n\n... [OUTPUT TRUNCATED - " + commaInt(omitted) + " bytes omitted out of " + commaInt(total) + " total] ...\n\n"
	out := string(raw[:head]) + notice + string(raw[total-tail:])
	meta["warning"] = "execute_code stdout was truncated; the script did run, but only " +
		"the captured head/tail output is included. Re-run only with " +
		"narrower output if the omitted data is required."
	return out, meta
}

func timeoutMessage(timeout int) string {
	return "Cell timed out after " + strconv.Itoa(timeout) + "s; the session kernel was killed and its " +
		"state was lost. The next execute_code call starts a fresh kernel."
}

// ExecuteCode runs Python in an isolated temp directory with official env
// scrubbing, timeout, and output typography. Persistent kernels and hermes_tools
// RPC are deferred. This slice is stricter than official default project-cwd
// mode (workdir is a per-call staging dir unless tests set Env.Cwd to a temp).
func ExecuteCode(args map[string]any, env Env) string {
	code, _ := args["code"].(string)
	if strings.TrimSpace(code) == "" {
		return officialJSON(map[string]any{"error": executeCodeEmptyError})
	}
	timeout := executeCodeTimeoutSeconds
	if timeout <= 0 {
		timeout = executeCodeTimeoutDefault
	}
	reset := argBool(args, "reset", false)

	stage, err := os.MkdirTemp("", "hermes-exec-*")
	if err != nil {
		return officialJSON(map[string]any{"status": "error", "error": "Failed to create isolated execute_code directory.", "tool_calls_made": 0, "duration_seconds": 0})
	}
	defer os.RemoveAll(stage)
	// Official project mode uses the session cwd; this slice keeps execution inside
	// the staging dir (strict-like isolation). When a test supplies a temp Cwd we
	// still do not chdir the parent process into unsandboxed paths: the child cwd
	// is the staging dir, with Cwd available as HERMES_SESSION_CWD only? No - that
	// could surprise. Decision: child cwd is staging always for this slice.
	// Tests write/read relative files inside the script by using absolute temp paths.
	cwd := stage
	script := filepath.Join(stage, "script.py")
	if err := os.WriteFile(script, []byte(code), 0o600); err != nil {
		return officialJSON(map[string]any{"status": "error", "error": "Failed to write execute_code script.", "tool_calls_made": 0, "duration_seconds": 0})
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		return officialJSON(map[string]any{"status": "error", "error": "Python 3 is not available.", "tool_calls_made": 0, "duration_seconds": 0})
	}
	cmd := exec.Command(python, "-u", script)
	cmd.Dir = cwd
	cmd.Env = scrubExecuteCodeEnv(os.Environ(), stage, cwd, env.HermesHome)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	start := time.Now()
	runErr := cmd.Start()
	if runErr != nil {
		return officialJSON(map[string]any{"status": "error", "error": "Failed to start Python.", "tool_calls_made": 0, "duration_seconds": 0})
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var waitErr error
	timedOut := false
	select {
	case waitErr = <-done:
	case <-time.After(time.Duration(timeout) * time.Second):
		timedOut = true
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		<-done
	}
	dur := time.Since(start).Seconds()
	// round to 2 decimals like official
	dur = float64(int(dur*100+0.5)) / 100

	outText := stdout.String()
	if stderr.Len() > 0 {
		if outText != "" && !strings.HasSuffix(outText, "\n") {
			outText += "\n"
		}
		outText += stderr.String()
	}
	outText = redact.CodeOutput(outText, false)
	clipped, meta := truncateExecuteStdout(outText)
	_ = reset

	if timedOut {
		msg := timeoutMessage(timeout)
		body := map[string]any{
			"status":           "timeout",
			"output":           withTimeoutNotice(clipped, msg),
			"exit_code":        -1,
			"error":            msg,
			"tool_calls_made":  0,
			"duration_seconds": dur,
			"kernel":           map[string]any{"mode": "ephemeral", "reused": false, "execution_count": 1, "state_reset": true},
		}
		for k, v := range meta {
			body[k] = v
		}
		return officialJSON(body)
	}
	exit := 0
	status := "success"
	var errMsg string
	if waitErr != nil {
		status = "error"
		if ee, ok := waitErr.(*exec.ExitError); ok {
			exit = ee.ExitCode()
		} else {
			exit = 1
		}
		errMsg = strings.TrimSpace(stderr.String())
		if errMsg == "" {
			errMsg = waitErr.Error()
		}
	}
	body := map[string]any{
		"status":           status,
		"output":           clipped,
		"exit_code":        exit,
		"tool_calls_made":  0,
		"duration_seconds": dur,
		"kernel":           map[string]any{"mode": "ephemeral", "reused": false, "execution_count": 1, "state_reset": reset},
	}
	if errMsg != "" && status == "error" {
		body["error"] = redact.CodeOutput(errMsg, false)
	}
	for k, v := range meta {
		body[k] = v
	}
	return officialJSON(body)
}

func withTimeoutNotice(stdoutText, timeoutMsg string) string {
	if stdoutText == "" {
		return "⏰ " + timeoutMsg
	}
	return stdoutText + "\n\n⏰ " + timeoutMsg
}
