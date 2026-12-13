package agent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/delegation"
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

// MakeSubagentRunner builds a tools.SubagentRunner that runs a child via RunLoop.
// Children get a stripped Env (no SubagentRunner → depth refused if nested without re-wire)
// and no tools by default (text-only child); pass toolNames to open a subset.
func MakeSubagentRunner(client Completer, parent tools.Env, model string, toolNames []string) tools.SubagentRunner {
	return func(ctx context.Context, task tools.SubagentTask) tools.SubagentResult {
		start := time.Now()
		if client == nil {
			return tools.SubagentResult{
				Status: "failed", ExitReason: "error",
				Error:           "delegate_task requires a parent agent context.",
				DurationSeconds: time.Since(start).Seconds(),
			}
		}
		prompt := task.Goal
		if strings.TrimSpace(task.Context) != "" {
			prompt = task.Goal + "\n\nContext:\n" + task.Context
		}
		childEnv := parent.ChildProcessEnv()
		defer childEnv.State.ReleaseProcesses()
		childEnv.DelegateDepth = parent.DelegateDepth + 1
		childEnv.ValidNames = toolNames
		childEnv.SubagentRunner = nil // re-bind below if nesting allowed
		childEnv.MaxSpawnDepth = parent.MaxSpawnDepth
		if childEnv.MaxSpawnDepth <= 0 {
			limits := delegation.Config(childEnv.HermesHome)
			childEnv.MaxSpawnDepth = limits.MaxSpawnDepth
		}
		if childEnv.DelegateDepth < childEnv.MaxSpawnDepth {
			// allow nested spawn with same client
			childEnv.SubagentRunner = MakeSubagentRunner(client, childEnv, model, toolNames)
		}
		var toolList []tools.OpenAITool
		if len(toolNames) > 0 {
			tl, err := tools.OpenAITools(toolNames)
			if err == nil {
				toolList = tl
			}
		}
		maxTurns := task.MaxIterations
		if maxTurns <= 0 {
			maxTurns = 40
		}
		res, err := RunLoop(ctx, LoopOpts{
			Client: client,
			Request: chatcompletions.Request{
				Messages: []chatcompletions.Message{{Role: "user", Content: prompt}},
				Model:    model,
				Tools:    toolList,
				Stream:   true,
			},
			MaxTurns:   maxTurns,
			ToolEnv:    childEnv,
			ValidNames: toolNames,
		})
		dur := time.Since(start).Seconds()
		if err != nil {
			return tools.SubagentResult{
				Summary: res.Final, Status: "failed", ExitReason: "error",
				APICalls: res.APICalls, DurationSeconds: dur,
				Error: fmt.Sprintf("%v", err), Model: model,
			}
		}
		summary := strings.TrimSpace(res.Final)
		usable := summary != "" && summary != "(empty)"
		truncated := strings.HasPrefix(res.ExitReason, "max_iterations_reached")
		status, exitReason := "completed", "completed"
		if truncated {
			exitReason = "max_iterations"
		}
		if !usable {
			status, exitReason = "failed", "error"
			return tools.SubagentResult{
				Summary: summary, Status: status, ExitReason: exitReason,
				APICalls: res.APICalls, DurationSeconds: dur, Truncated: truncated,
				Error: "Subagent did not produce a response.", Model: model,
			}
		}
		return tools.SubagentResult{
			Summary: summary, Status: status, ExitReason: exitReason,
			APICalls: res.APICalls, DurationSeconds: dur, Truncated: truncated, Model: model,
		}
	}
}
