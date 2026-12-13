package tuigateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
)

var cliExecRunner = defaultCLIExecRunner

func init() { Register("cli.exec", cliExec) }

func cliExec(c Conn, id any, params map[string]any) any {
	if bad := RejectExtra(id, "cli.exec", params, "argv", "timeout", "profile"); bad != nil {
		return bad
	}
	raw, ok := params["argv"].([]any)
	if !ok {
		return Err(id, 4003, "argv must be list[str]")
	}
	argv := make([]string, 0, len(raw))
	for _, value := range raw {
		arg, ok := value.(string)
		if !ok {
			return Err(id, 4003, "argv must be list[str]")
		}
		argv = append(argv, arg)
	}
	if hint := blockedCLIArgv(argv); hint != "" {
		return OK(id, map[string]any{"blocked": true, "hint": hint, "code": -1, "output": ""})
	}
	timeout := 240
	if value := params["timeout"]; value != nil {
		var seconds float64
		switch number := value.(type) {
		case float64:
			seconds = number
		case float32:
			seconds = float64(number)
		case int:
			seconds = float64(number)
		case int64:
			seconds = float64(number)
		case json.Number:
			parsed, err := number.Float64()
			if err != nil {
				return InvalidParams(id, "cli.exec", "timeout", "Input should be a valid integer")
			}
			seconds = parsed
		default:
			return InvalidParams(id, "cli.exec", "timeout", "Input should be a valid integer")
		}
		timeout = int(seconds)
	}
	timeout = min(timeout, 600)
	profile := strings.TrimSpace(strOrEmpty(params["profile"]))
	if c.Authority != nil {
		if profile != "" && profile != "default" && profile != c.Authority.Profile {
			return refused(id, "profile_mismatch", "profile")
		}
		profile = c.Authority.Profile
	} else if profile != "" {
		dir, ok := projectHome(profile)
		if !ok {
			return Err(id, 4064, fmt.Sprintf("profile '%s' not found", profile))
		}
		profile = dir
	}
	ctx := context.Background()
	if c.transport != nil {
		ctx = c.transport.ctx
	}
	result, err := cliExecRunner(ctx, argv, time.Duration(timeout)*time.Second, profile)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return Err(id, 5016, "cli.exec: timeout")
		}
		return Err(id, 5017, "could not start hermes CLI")
	}
	output := joinCLIOutput(result.Stdout, result.Stderr)
	output = redact.RedactProfileVaultValues(profile, output)
	output = redact.Force(output)
	output = truncateRunes(output, 48000)
	if output == "" {
		output = "(no output)"
	}
	return OK(id, map[string]any{"blocked": false, "code": result.ExitCode, "output": output})
}

func blockedCLIArgv(argv []string) string {
	if len(argv) == 0 {
		return "bare `hermes` is interactive — use `/hermes chat -q …` or run `hermes` in another terminal"
	}
	head := []string{strings.ToLower(argv[0])}
	if len(argv) > 1 {
		head = append(head, strings.ToLower(argv[1]))
	}
	switch head[0] {
	case "setup":
		return "`hermes setup` needs a full terminal — run it outside the TUI"
	case "gateway":
		return "`hermes gateway` is long-running — run it in another terminal"
	}
	if len(head) == 2 && head[0] == "sessions" && head[1] == "browse" {
		return "`hermes sessions browse` is interactive — use /resume here, or run browse in another terminal"
	}
	if len(head) == 2 && head[0] == "config" && head[1] == "edit" {
		return "`hermes config edit` needs $EDITOR in a real terminal"
	}
	return ""
}

type cliExecResult struct {
	Stdout, Stderr []byte
	ExitCode       int
}

func defaultCLIExecRunner(ctx context.Context, argv []string, timeout time.Duration, profile string) (cliExecResult, error) {
	executable, err := os.Executable()
	if err != nil {
		return cliExecResult{}, err
	}
	helper := "__hermes_cli_exec__"
	child := append([]string{helper}, argv...)
	env := proc.HermesSubprocessEnv(nil, true)
	if profile != "" {
		env["HERMES_HOME"] = profile
		env["HERMES_PROFILE"] = filepath.Base(profile)
		if filepath.Base(filepath.Dir(profile)) == "profiles" {
			env["HERMES_PROFILE"] = filepath.Base(profile)
		} else {
			delete(env, "HERMES_PROFILE")
		}
	}
	result := proc.Run(ctx, proc.Cmd{Argv: append([]string{executable}, child...), Dir: currentWorkingDir(), Env: proc.EnvList(env), Timeout: timeout, Grace: time.Second, Drain: time.Second, MaxOutput: 128 << 10})
	if result.TimedOut {
		return cliExecResult{}, context.DeadlineExceeded
	}
	if result.Err != nil {
		return cliExecResult{}, result.Err
	}
	return cliExecResult{Stdout: result.Stdout, Stderr: result.Stderr, ExitCode: result.ExitCode}, nil
}

func joinCLIOutput(stdout, stderr []byte) string {
	parts := []string{}
	for _, part := range [][]byte{stdout, stderr} {
		if text := strings.TrimSpace(string(part)); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n")
}

func truncateRunes(text string, limit int) string {
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	runes := []rune(text)
	return string(runes[:limit])
}

// ExecuteCLIHelper is called by cmd/hermes before importing the CLI package.
// Keeping the dispatch here avoids a tuigateway -> cli -> tuigateway cycle.
func ExecuteCLIHelper(argv []string) int {
	if len(argv) == 0 || argv[0] != "__hermes_cli_exec__" {
		return -1
	}
	command := exec.Command(os.Args[0], argv[1:]...)
	command.Stdin = os.Stdin
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	command.Env = os.Environ()
	if err := command.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "could not start hermes CLI")
		return 127
	}
	code := 0
	if err := command.Wait(); err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			code = exit.ExitCode()
		} else {
			code = 1
		}
	}
	return code
}
