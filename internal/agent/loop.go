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
	// A nil ValidNames infers the request/default names. An explicit empty
	// slice permits no calls, even if the model fabricates one.
	ValidNames []string
	// StoredUserContent is the durable user row for this turn. API-only notes
	// belong in Request.Messages and must never enter the transcript.
	StoredUserContent string
	APIUserContent    string
	// MultimodalSummary overrides how an envelope's complete text is shown in
	// the durable transcript. The API message keeps every text part.
	MultimodalSummary func(toolName, summary string) string
	// AllowToolImages controls image tool results for this model route. Nil
	// keeps native images enabled for existing OpenAI-compatible clients.
	AllowToolImages *bool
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
	if valid == nil {
		valid = namesFrom(req.Tools)
	}
	env := opts.ToolEnv
	if env.DelegateDepth > 0 && len(req.Tools) == 0 {
		// A text-only child cannot gain default tools by fabricating a call.
		valid = nil
	} else if len(env.ValidNames) > 0 {
		var scoped []string
		for _, name := range valid {
			if nameIn(name, env.ValidNames) {
				scoped = append(scoped, name)
			}
		}
		valid = scoped
	}
	env.ValidNames = valid
	if env.State == nil {
		env.State = tools.NewFiniteSessionState()
		defer env.State.ReleaseProcesses()
	}

	var apiCalls int
	for apiCalls < maxTurns {
		apiCalls++
		for _, notice := range env.State.ProcessNotifications() {
			msgs = append(msgs, chatcompletions.Message{Role: "user", Content: notice})
		}
		req.Messages = msgs
		req.Messages = append([]chatcompletions.Message(nil), msgs...)
		EvictStaleOutboundToolImages(req.Messages)
		res, err := opts.Client.Complete(ctx, req)
		if err != nil {
			if err != nil {
				return LoopResult{Messages: msgs, APICalls: apiCalls, ExitReason: "api_error"}, err
			}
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
			message, _ := toolResultWithSummary(tc, body, nil)
			if opts.MultimodalSummary != nil {
				message.ToolSummary = opts.MultimodalSummary(tc.Function.Name, message.ToolSummary)
			}
			applyToolImagePolicy(&message, tc.Function.Name, opts.AllowToolImages)
			msgs = append(msgs, message)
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

func toolResultMessage(tc chatcompletions.ToolCall, body string) chatcompletions.Message {
	message, _ := toolResultWithSummary(tc, body, nil)
	return message
}

func toolResultWithSummary(tc chatcompletions.ToolCall, body string, summarize func(string) string) (chatcompletions.Message, string) {
	text, summary, images, multimodal := chatcompletions.DecodeMultimodalToolResultParts(body)
	if !multimodal {
		message := chatcompletions.Message{
			Role:       "tool",
			Name:       tc.Function.Name,
			ToolCallID: tc.ID,
			Content:    body,
		}
		return message, body
	}
	if summarize != nil && summary != "" {
		summary = summarize(summary)
	}
	message := chatcompletions.Message{
		Role:        "tool",
		Name:        tc.Function.Name,
		ToolCallID:  tc.ID,
		Content:     text,
		ToolSummary: summary,
		Images:      images,
	}
	return message, summary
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
		return nil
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
