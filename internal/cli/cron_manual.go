package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/agent"
	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/cron"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
	"github.com/syntrofic/hermes-agent-go/internal/toolsets"
)

func init() {
	Register("cron run", cmdCronRun)
	Register("cron cancel", cmdCronCancel)
	cron.PromptRunner = runCronPrompt
}

// Per-job allowlists replace platform defaults. An explicit empty list must
// stay empty. The global denylist applies last, even to a per-job override.
func cronToolNames(j cron.Job) ([]string, error) {
	cfg, err := config.LoadUser(home.ConfigPath())
	if err != nil {
		return nil, fmt.Errorf("cron toolset resolution failed: %w", err)
	}
	view := toolsets.NewView(cfg)
	var enabled []string
	if v := j.Extra["enabled_toolsets"]; len(v) > 0 {
		if err := json.Unmarshal(v, &enabled); err != nil {
			return nil, fmt.Errorf("invalid enabled_toolsets: %w", err)
		}
	}
	if enabled == nil {
		if raw, ok := config.GetNested(cfg, []string{"platform_toolsets", "cron"}); ok && raw != nil {
			if _, ok := toolsets.ParsePlatformToolsetsValue(raw); !ok {
				return nil, fmt.Errorf("invalid platform_toolsets.cron: expected toolset list")
			}
		}
		enabled = view.PlatformTools(cfg, "cron", false).Sorted()
	}
	disabled := []string{"messaging", "clarify"}
	allowScheduling, _ := config.GetNested(cfg, []string{"cron", "allow_agent_scheduling"})
	if allowScheduling != true {
		disabled = append(disabled, "cronjob")
	}
	if user, ok := config.GetNested(cfg, []string{"agent", "disabled_toolsets"}); ok {
		disabled = append(disabled, toolsets.ParseConfigStringList(user)...)
	}
	scope := toolsets.Set{}
	view.ApplySelection(scope, enabled, false)
	view.ApplySelection(scope, disabled, true)
	// Expose allowed local tools by name. No indirect tool_call bridge can
	// reach a server, plugin, or another local tool outside this list.
	available := append([]string(nil), tools.DefaultOneshotNames...)
	available = append(available, "cronjob_manage", "process_manage", "session_search", "todo_list", "text_to_speech")
	names := make([]string, 0, len(available))
	for _, name := range available {
		if scope[name] {
			names = append(names, name)
		}
	}
	return names, nil
}

// Keep the dependency on the agent loop at the CLI boundary. Jobs receive
// fresh sessions, and their model overrides apply only to this one run.
func runCronPrompt(ctx context.Context, j cron.Job) (cron.RunResult, error) {
	names, err := cronToolNames(j)
	if err != nil {
		return cron.RunResult{}, err
	}
	model, _ := j.Model.(string)
	provider, _ := j.Provider.(string)
	var reasoning string
	_ = json.Unmarshal(j.Extra["reasoning_effort"], &reasoning)
	var stdout, stderr bytes.Buffer
	rc := agent.RunOneshot(ctx, &stdout, &stderr, agent.OneshotOpts{Query: j.Prompt, Model: model, Provider: provider, Reasoning: reasoning, ToolNames: names, RestrictTools: true})
	res := cron.RunResult{ExitCode: rc, Output: stdout.String()}
	if rc != 0 {
		res.Error = strings.TrimSpace(stderr.String())
	}
	return res, nil
}

func cmdCronRun(c *Ctx) int {
	ref := strArg(c, "job_id")
	res, err := cronStore().RunManual(context.Background(), ref, "", nil)
	if err != nil {
		fmt.Fprintln(c.Stdout, config.Color("Failed to run job: "+err.Error(), config.ColorRed))
		return 1
	}
	fmt.Fprintln(c.Stdout, config.Color(fmt.Sprintf("Triggered job: %s (%s)", res.Job.Name, ref), config.ColorGreen))
	if next := cron.JobNextRun(res.Job); next != "" {
		fmt.Fprintln(c.Stdout, "  Next run: "+next)
	}
	switch {
	case res.Skipped != "":
		fmt.Fprintln(c.Stdout, "  "+res.Skipped)
	case res.Cancelled:
		fmt.Fprintln(c.Stdout, "  Ran now: cancelled.")
	case res.Success:
		fmt.Fprintln(c.Stdout, "  Ran now: succeeded.")
	default:
		fmt.Fprintln(c.Stdout, "  Ran now: failed.")
		return 1
	}
	return 0
}

func cmdCronCancel(c *Ctx) int {
	ref := strArg(c, "job_id")
	s := cronStore()
	j, err := s.Resolve(ref)
	var request *cron.Cancellation
	if err == nil {
		request, err = s.CancelRun(j.ID, strArg(c, "reason"))
	}
	if err != nil {
		fmt.Fprintln(c.Stdout, config.Color("Failed to cancel run: "+err.Error(), config.ColorRed))
		return 1
	}
	label := fmt.Sprintf("%s (%s)", j.Name, ref)
	if request == nil {
		fmt.Fprintln(c.Stdout, config.Color("Nothing to cancel for "+label, config.ColorYellow))
		return 0
	}
	fmt.Fprintln(c.Stdout, config.Color("Cancel requested for "+label, config.ColorGreen))
	fmt.Fprintf(c.Stdout, "  Execution: %s (pid %d)\n  Cancel requested; the run stops at its next cancel check.\n", request.ExecutionID, request.PID)
	return 0
}
