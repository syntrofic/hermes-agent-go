package agent

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/auxclient"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

// SkillsReviewToolNames is the curator --consolidate fork toolset (skills only).
var SkillsReviewToolNames = []string{"skills_list", "skill_view", "skill_manage"}

// SkillsReviewOpts configures RunSkillsReview (official _run_llm_review subset).
type SkillsReviewOpts struct {
	Prompt string
	// Task defaults to "curator" (auxiliary.curator).
	Task string
	// Resolve overrides (tests).
	Resolve auxclient.ResolveOpts
	// Client injects a Completer (tests / mock HTTP).
	Client Completer
	// MaxTurns caps the tool loop; 0 → 16 (official review loop bound).
	MaxTurns int
	// ToolNames overrides SkillsReviewToolNames (tests).
	ToolNames []string
}

// RunSkillsReview forks a short agent loop with only the skills toolset and
// returns the curator ReviewRunner llm_meta map:
// {final, summary, model, provider, tool_calls, error}.
//
// Wire after lane 04 curator lands on main (do not edit their PR branch):
//
//	curator.ReviewRunner = func(prompt string) *pyval.Map {
//	    return agent.RunSkillsReview(ctx, agent.SkillsReviewOpts{Prompt: prompt})
//	}
func RunSkillsReview(ctx context.Context, opts SkillsReviewOpts) *pyval.Map {
	meta := func(summary string, errv any) *pyval.Map {
		m := pyval.NewMap()
		m.Set("final", "")
		m.Set("summary", summary)
		m.Set("model", "")
		m.Set("provider", "")
		m.Set("tool_calls", []any{})
		m.Set("error", errv)
		return m
	}
	prompt := strings.TrimSpace(opts.Prompt)
	if prompt == "" {
		return meta("no change", "empty prompt")
	}
	task := strings.TrimSpace(opts.Task)
	if task == "" {
		task = "curator"
	}
	ropts := opts.Resolve
	ropts.Task = task
	resolved, err := auxclient.Resolve(ropts)
	if err != nil {
		msg := fmt.Sprintf("error: %v", err)
		return meta(msg, msg)
	}
	client := opts.Client
	if client == nil {
		c := auxclient.Dial(resolved.Runtime)
		if c == nil {
			msg := fmt.Sprintf("error: %s not implemented", resolved.Runtime.APIMode)
			return meta(msg, msg)
		}
		client = c
	}
	names := opts.ToolNames
	if len(names) == 0 {
		names = append([]string{}, SkillsReviewToolNames...)
	}
	toolList, err := tools.OpenAITools(names)
	if err != nil {
		msg := fmt.Sprintf("error: %v", err)
		return meta(msg, msg)
	}
	effort := resolved.Effort
	if effort == "" {
		effort = "medium"
	}
	req := chatcompletions.Request{
		Messages: []chatcompletions.Message{
			{Role: "user", Content: prompt},
		},
		Model:           resolved.Runtime.Model,
		ReasoningEffort: effort,
		Stream:          true,
		StreamOptions:   &chatcompletions.StreamOptions{IncludeUsage: true},
		Tools:           toolList,
	}
	cwd, _ := os.Getwd()
	userHome, _ := os.UserHomeDir()
	maxTurns := opts.MaxTurns
	if maxTurns <= 0 {
		maxTurns = 16
	}
	loop, err := RunLoop(ctx, LoopOpts{
		Client:   client,
		Request:  req,
		MaxTurns: maxTurns,
		ToolEnv: tools.Env{
			Cwd:        cwd,
			Home:       userHome,
			HermesHome: home.Dir(),
			ValidNames: names,
			State:      tools.NewSessionState(),
		},
		ValidNames: names,
	})
	out := pyval.NewMap()
	out.Set("final", "")
	out.Set("summary", "no change")
	out.Set("model", resolved.Runtime.Model)
	out.Set("provider", resolved.Provider)
	out.Set("tool_calls", []any{})
	out.Set("error", nil)
	if err != nil {
		msg := fmt.Sprintf("error: %v", err)
		out.Set("summary", msg)
		out.Set("error", msg)
		return out
	}
	final := strings.TrimSpace(loop.Final)
	out.Set("final", final)
	summary := final
	if rs := []rune(summary); len(rs) > 240 {
		summary = string(rs[:240]) + "…"
	}
	if summary == "" {
		summary = "no change"
	}
	out.Set("summary", summary)
	out.Set("tool_calls", collectToolCalls(loop.Messages))
	return out
}

func collectToolCalls(msgs []chatcompletions.Message) []any {
	var out []any
	for _, m := range msgs {
		for _, tc := range m.ToolCalls {
			args := tc.Function.Arguments
			if len(args) > 400 {
				args = args[:400] + "…"
			}
			out = append(out, map[string]any{
				"name":      tc.Function.Name,
				"arguments": args,
			})
		}
	}
	return out
}
