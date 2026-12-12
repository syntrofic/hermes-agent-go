package tuigateway

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

// Official methods_tools.py shell.exec: hardline/dangerous gate, then
// shell=True capture with scrubbed env; stdout/stderr redacted and tailed.

func init() {
	Register("shell.exec", func(c Conn, rid any, params map[string]any) any {
		cmdRaw, present := params["command"]
		if !present {
			cmdRaw = ""
		}
		if !PyTruthy(cmdRaw) {
			return Err(rid, 4004, "empty command")
		}
		cmd, ok := cmdRaw.(string)
		if !ok {
			// Official approval.detect_hardline_command(cmd) raises before a reply.
			switch cmdRaw.(type) {
			case []any:
				return HandlerError(rid, "normalize() argument 2 must be str, not list")
			default:
				return HandlerError(rid, fmt.Sprintf("object of type '%s' has no len()", PyTypeName(cmdRaw)))
			}
		}
		hardline, dangerous, desc := tools.DetectShellCommand(cmd)
		if hardline {
			return Err(rid, 4005, "blocked (hardline): "+desc+". Use the agent for dangerous commands.")
		}
		if dangerous {
			return Err(rid, 4005, "blocked: "+desc+". Use the agent for dangerous commands.")
		}
		envMap := proc.BuildSubprocessEnv(nil, proc.BuildOptions{})
		env := make([]string, 0, len(envMap))
		for k, v := range envMap {
			env = append(env, k+"="+v)
		}
		cwd, _ := os.Getwd()
		res := proc.Run(context.Background(), proc.Cmd{
			Argv:    []string{"/bin/sh", "-c", cmd},
			Dir:     cwd,
			Env:     env,
			Timeout: 30 * time.Second,
			Grace:   time.Second,
			Drain:   time.Second,
		})
		if res.TimedOut {
			return Err(rid, 5002, "command timed out (30s)")
		}
		if res.Err != nil {
			return Err(rid, 5003, res.Err.Error())
		}
		stdout := shellRPCTail(string(res.Stdout), 4000)
		stderr := shellRPCTail(string(res.Stderr), 2000)
		return OK(rid, map[string]any{"stdout": stdout, "stderr": stderr, "code": res.ExitCode})
	})
}

// subprocess.run(text=True) translates CRLF and bare CR. Redact before the
// Python-style Unicode slice so split credentials cannot cross the boundary.
func shellRPCTail(text string, limit int) string {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	out := []rune(redact.SensitiveText(text, redact.Options{Force: true, RedactURLCredentials: true}))
	return string(out[max(0, len(out)-limit):])
}
