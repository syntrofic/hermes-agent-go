package auxclient

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/provider"
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
)

// CallOpts is a single auxiliary completion (official call_llm oneshot subset).
type CallOpts struct {
	Temperature *float64
	MaxTokens   *int
	ResolveOpts
	// Messages, when set, are sent as-is. Otherwise System+User build a 1–2 message request.
	Messages []chatcompletions.Message
	System   string
	User     string
	// Client overrides Dial (tests inject httptest).
	Client Completer
	// Timeout overrides task timeout; 0 → task/default 60s.
	Timeout time.Duration
}

// CallResult is the model text plus the route that served it.
type CallResult struct {
	Content  string
	Provider string
	Model    string
	APIMode  string
	Runtime  provider.Runtime
}

// Call resolves the aux route and runs one completion (no tools).
// Success paths must use mock HTTP in tests; Dial never logs API keys.
func Call(ctx context.Context, opts CallOpts) (CallResult, error) {
	res, err := Resolve(opts.ResolveOpts)
	if err != nil {
		return CallResult{}, err
	}
	client := opts.Client
	if client == nil {
		client = Dial(res.Runtime)
	}
	if client == nil {
		return CallResult{}, fmt.Errorf("%s: not implemented yet in hermes-agent-go (see PARITY.md)", res.Runtime.APIMode)
	}

	msgs := opts.Messages
	if len(msgs) == 0 {
		if strings.TrimSpace(opts.System) != "" {
			msgs = append(msgs, chatcompletions.Message{Role: "system", Content: opts.System})
		}
		if strings.TrimSpace(opts.User) == "" {
			return CallResult{}, fmt.Errorf("auxclient: empty user message")
		}
		msgs = append(msgs, chatcompletions.Message{Role: "user", Content: opts.User})
	}

	effort := res.Effort
	if effort == "" {
		effort = "medium"
	}
	req := chatcompletions.Request{
		Temperature:     opts.Temperature,
		MaxTokens:       opts.MaxTokens,
		Messages:        msgs,
		Model:           res.Runtime.Model,
		ReasoningEffort: effort,
		Stream:          true,
		StreamOptions:   &chatcompletions.StreamOptions{IncludeUsage: true},
	}

	timeout := opts.Timeout
	if timeout <= 0 && res.Block.TimeoutSec > 0 {
		timeout = time.Duration(res.Block.TimeoutSec * float64(time.Second))
	}
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var out chatcompletions.Result
	if opts.Temperature != nil {
		out, err = CompleteWithParameterRungs(cctx, client, req, nil)
	} else {
		out, err = client.Complete(cctx, req)
	}
	if err != nil {
		return CallResult{Provider: res.Provider, Model: res.Runtime.Model, APIMode: res.Runtime.APIMode, Runtime: res.Runtime}, err
	}
	return CallResult{
		Content:  out.Content,
		Provider: res.Provider,
		Model:    res.Runtime.Model,
		APIMode:  res.Runtime.APIMode,
		Runtime:  res.Runtime,
	}, nil
}
