package cron

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

// RunResult is one job execution outcome.
type RunResult struct {
	Output   string
	ExitCode int
	Error    string
}

// Runner fires one due job body (prompt / script / monitor). Tests inject fakes.
type Runner interface {
	Run(ctx context.Context, job Job) (RunResult, error)
}

// Delivery sends run output to job.deliver targets. Nil Delivery is a local
// no-op. Must be idempotent w.r.t. FireID/execution_id. Cron must not import
// gateway — lane 06 plugs Delivery in.
type Delivery interface {
	Deliver(ctx context.Context, job Job, fire FireRecord) error
}

// FireRecord is one fired execution.
type FireRecord struct {
	FireID     string
	JobID      string
	StartedAt  time.Time
	Finished   time.Time
	Result     RunResult
	OutputPath string
	Owner      string
}

// PromptRunner runs a prompt job via the agent loop. Set by CLI once api_modes /
// aux wiring is available; DefaultRunner falls back to a clear error if unset.
var PromptRunner func(ctx context.Context, job Job) (RunResult, error)

// DefaultRunner runs script jobs through internal/proc and prompt jobs through
// PromptRunner (agent loop / api_modes).
type DefaultRunner struct {
	// Home is HERMES_HOME (scripts resolve under Home/scripts). Empty → $HERMES_HOME.
	Home string
}

func (r DefaultRunner) Run(ctx context.Context, job Job) (RunResult, error) {
	if script := JobScript(job); script != "" {
		res, err := r.runScript(ctx, job, script)
		if err != nil || job.NoAgent || res.ExitCode != 0 || res.Error != "" {
			return res, err
		}
		job.Prompt += "\n\nScript output:\n" + res.Output
	}
	if job.NoAgent {
		return RunResult{}, fmt.Errorf("%s", NoAgentNeedsScript)
	}
	if len(job.Skills) > 0 {
		job.Prompt = "Use these skills: " + strings.Join(job.Skills, ", ") + "\n\n" + job.Prompt
	}
	if strings.TrimSpace(job.Prompt) == "" {
		return RunResult{ExitCode: 1, Error: "job has neither prompt nor script"}, nil
	}
	if err := CheckGatewayLifecycle(job.Prompt, "", r.Home); err != nil {
		return RunResult{}, err
	}
	if PromptRunner == nil {
		return RunResult{ExitCode: 70, Error: "cron prompt runner not wired (agent loop)"}, nil
	}
	return PromptRunner(ctx, job)
}

func (r DefaultRunner) runScript(ctx context.Context, job Job, script string) (RunResult, error) {
	home := strings.TrimSpace(r.Home)
	if home == "" {
		home = strings.TrimSpace(os.Getenv("HERMES_HOME"))
	}
	if err := ValidateScriptPath(home, script, true); err != nil {
		return RunResult{}, err
	}
	if issue := NewStore(home).scriptIssue(script); issue != "" {
		return RunResult{}, fmt.Errorf("%s", issue)
	}
	if err := CheckGatewayLifecycle(job.Prompt, script, home); err != nil {
		return RunResult{}, err
	}
	abs := filepath.Join(home, "scripts", filepath.FromSlash(script))
	interpreter := "python3"
	if ext := strings.ToLower(filepath.Ext(script)); ext == ".sh" || ext == ".bash" {
		interpreter = "/bin/bash"
	} else if raw := job.Extra["interpreter"]; len(raw) > 0 {
		var path string
		if json.Unmarshal(raw, &path) == nil && path != "" {
			interpreter = expandUser(path)
		}
	}
	envMap := proc.BuildSubprocessEnv(nil, proc.BuildOptions{})
	cmd := proc.Cmd{
		Argv: []string{interpreter, abs},
		Dir:  JobWorkdir(job),
		Env:  proc.EnvList(envMap),
	}
	timeout, err := strconv.Atoi(strings.TrimSpace(os.Getenv("HERMES_CRON_SCRIPT_TIMEOUT")))
	if err != nil || timeout <= 0 {
		timeout = readSettings(home).ScriptTimeout
	}
	if timeout <= 0 || timeout > int((1<<63-1)/time.Second) {
		timeout = 3600
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	res := proc.Run(ctx, cmd)
	out := string(res.Stdout)
	if len(res.Stderr) > 0 {
		if out != "" {
			out += "\n"
		}
		out += string(res.Stderr)
	}
	rr := RunResult{Output: out, ExitCode: res.ExitCode}
	if res.Err != nil {
		rr.Error = res.Err.Error()
		rr.ExitCode = 1
	} else if res.ExitCode != 0 {
		rr.Error = fmt.Sprintf("script exit %d", res.ExitCode)
	}
	return rr, nil
}
