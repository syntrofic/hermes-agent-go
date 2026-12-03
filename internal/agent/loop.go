package agent

import (
	"context"
	"fmt"
	"math"

	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

// MaxIterationsUnlimited is official TURN_LIMIT_UNLIMITED (no practical cap).
const MaxIterationsUnlimited = math.MaxInt

// Completer is the turn client used by RunLoop (chat completions, Anthropic Messages, Gemini native, or official OpenAI Responses).
type Completer interface {
	Complete(ctx context.Context, req chatcompletions.Request) (chatcompletions.Result, error)
}

// LoopOpts configures one conversation turn (oneshot or later REPL).
type LoopOpts struct {
	Client   Completer
	Request  chatcompletions.Request
	MaxTurns int // 0 or negative = unlimited
	ToolEnv  tools.Env
	// ValidNames, if empty, is Request tool names / DefaultOneshotNames.
	ValidNames []string
}

// LoopResult is the outcome of the tool-calling loop.
type LoopResult struct {
	Final      string
	Messages   []chatcompletions.Message
	APICalls   int
	ExitReason string
}

// RunLoop posts chat completions, executes tool_calls sequentially, and
// continues until a text reply or the official max-iterations path.
func RunLoop(ctx context.Context, opts LoopOpts) (LoopResult, error) {
	maxTurns := opts.MaxTurns
	if maxTurns <= 0 {
		maxTurns = MaxIterationsUnlimited
	}
	req := opts.Request
	msgs := append([]chatcompletions.Message(nil), req.Messages...)
	valid := opts.ValidNames
	if len(valid) == 0 {
		valid = namesFrom(req.Tools)
	}
	env := opts.ToolEnv
	if len(env.ValidNames) == 0 {
		env.ValidNames = valid
	}
	if env.State == nil {
		env.State = tools.NewSessionState()
	}

	var apiCalls int
	for apiCalls < maxTurns {
		apiCalls++
		req.Messages = msgs
		res, err := opts.Client.Complete(ctx, req)
		if err != nil {
			return LoopResult{Messages: msgs, APICalls: apiCalls, ExitReason: "api_error"}, err
		}
		if len(res.ToolCalls) == 0 {
			msgs = append(msgs, chatcompletions.Message{Role: "assistant", Content: res.Content})
			return LoopResult{Final: res.Content, Messages: msgs, APICalls: apiCalls, ExitReason: "text_response"}, nil
		}
		calls := normalizeCalls(res.ToolCalls)
		asst := chatcompletions.Message{Role: "assistant", Content: res.Content, ToolCalls: calls}
		msgs = append(msgs, asst)
		for _, tc := range calls {
			body := runOne(tc, env, valid)
			msgs = append(msgs, chatcompletions.Message{
				Role:       "tool",
				Name:       tc.Function.Name,
				ToolCallID: tc.ID,
				Content:    body,
			})
		}
	}

	// Official finalize: one extra toolless request with the stable summary nudge.
	msgs = append(msgs, chatcompletions.Message{Role: "user", Content: tools.MaxIterationsSummaryRequest})
	summaryReq := req
	summaryReq.Messages = msgs
	summaryReq.Tools = nil
	apiCalls++
	res, err := opts.Client.Complete(ctx, summaryReq)
	if err != nil || res.Content == "" {
		text := maxIterationsNoSummary(maxTurns)
		msgs = append(msgs, chatcompletions.Message{Role: "assistant", Content: text})
		return LoopResult{Final: text, Messages: msgs, APICalls: apiCalls, ExitReason: fmt.Sprintf("max_iterations_reached(%d/%d)", apiCalls-1, maxTurns)}, errIgnore(err)
	}
	msgs = append(msgs, chatcompletions.Message{Role: "assistant", Content: res.Content})
	return LoopResult{Final: res.Content, Messages: msgs, APICalls: apiCalls, ExitReason: fmt.Sprintf("max_iterations_reached(%d/%d)", apiCalls-1, maxTurns)}, nil
}

func errIgnore(err error) error {
	// Summary failure falls back to the official copy; the turn still completes.
	return nil
}

func maxIterationsNoSummary(limit int) string {
	return fmt.Sprintf("I ran out of steps for this turn (%d tool calls) before finishing, and couldn't produce a summary. Send `continue` to keep going, or raise `max_iterations` in your config.", limit)
}

func namesFrom(ts []tools.OpenAITool) []string {
	if len(ts) == 0 {
		return append([]string(nil), tools.DefaultOneshotNames...)
	}
	out := make([]string, 0, len(ts))
	for _, t := range ts {
		if n, _ := t.Function["name"].(string); n != "" {
			out = append(out, n)
		}
	}
	return out
}

func normalizeCalls(calls []chatcompletions.ToolCall) []chatcompletions.ToolCall {
	out := make([]chatcompletions.ToolCall, len(calls))
	for i, tc := range calls {
		tc.Index = 0
		if tc.Type == "" {
			tc.Type = "function"
		}
		if tc.ID == "" {
			tc.ID = fmt.Sprintf("call_%d", i+1)
		}
		out[i] = tc
	}
	return out
}

func runOne(tc chatcompletions.ToolCall, env tools.Env, valid []string) string {
	name := tc.Function.Name
	if !nameIn(name, valid) {
		return tools.InvalidNameResult(name, valid)
	}
	return tools.Dispatch(name, tc.Function.Arguments, env)
}

func nameIn(name string, names []string) bool {
	for _, n := range names {
		if n == name {
			return true
		}
	}
	return false
}
