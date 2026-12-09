package auxclient

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// ParameterRung strips one rejected request field and retries.
type ParameterRung struct {
	Name    string
	Matches func(err error) bool
	Strip   func(req *chatcompletions.Request) bool // true if changed
}

// DefaultParameterRungs mirrors official temperature → reasoning → max_tokens order (subset).
func DefaultParameterRungs() []ParameterRung {
	return []ParameterRung{
		{
			Name: "temperature",
			Matches: func(err error) bool {
				s := strings.ToLower(err.Error())
				return strings.Contains(s, "temperature") || strings.Contains(s, "unsupported_parameter")
			},
			Strip: func(req *chatcompletions.Request) bool {
				if req.Temperature == nil {
					return false
				}
				req.Temperature = nil
				return true
			},
		},
		{
			Name: "reasoning_effort",
			Matches: func(err error) bool {
				s := strings.ToLower(err.Error())
				return strings.Contains(s, "reasoning") || strings.Contains(s, "reasoning_effort")
			},
			Strip: func(req *chatcompletions.Request) bool {
				if req.ReasoningEffort == "" {
					return false
				}
				req.ReasoningEffort = ""
				return true
			},
		},
		{
			Name: "max_tokens",
			Matches: func(err error) bool {
				s := strings.ToLower(err.Error())
				return strings.Contains(s, "max_tokens") || strings.Contains(s, "max_completion_tokens") ||
					strings.Contains(s, "unsupported_parameter")
			},
			Strip: func(req *chatcompletions.Request) bool {
				if req.MaxTokens == nil {
					return false
				}
				req.MaxTokens = nil
				return true
			},
		},
	}
}

// CompleteWithParameterRungs runs Complete; on matching 4xx-style errors, strips and retries.
func CompleteWithParameterRungs(ctx context.Context, client Completer, req chatcompletions.Request, rungs []ParameterRung) (chatcompletions.Result, error) {
	if client == nil {
		return chatcompletions.Result{}, fmt.Errorf("auxclient: nil Completer")
	}
	if rungs == nil {
		rungs = DefaultParameterRungs()
	}
	out, err := client.Complete(ctx, req)
	if err == nil {
		return out, nil
	}
	remaining := append([]ParameterRung(nil), rungs...)
	for len(remaining) > 0 {
		var hit *ParameterRung
		idx := -1
		for i := range remaining {
			if remaining[i].Matches(err) {
				hit = &remaining[i]
				idx = i
				break
			}
		}
		if hit == nil {
			return out, err
		}
		cp := req
		if !hit.Strip(&cp) {
			// already stripped — drop rung
			remaining = append(remaining[:idx], remaining[idx+1:]...)
			continue
		}
		req = cp
		remaining = append(remaining[:idx], remaining[idx+1:]...)
		out, err = client.Complete(ctx, req)
		if err == nil {
			return out, nil
		}
	}
	return out, err
}

// CallWithLadder runs Call-shaped resolve, then CompleteWithParameterRungs, then
// fallback_chain (CallWithRecovery), then credential-pool rotation for the provider.
func CallWithLadder(ctx context.Context, opts CallOpts) (CallResult, error) {
	// Primary with parameter rungs.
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
		Messages: msgs, Model: res.Runtime.Model, ReasoningEffort: effort,
		Stream: true, StreamOptions: &chatcompletions.StreamOptions{IncludeUsage: true},
	}
	// Optional temperature/max_tokens from task extra_body
	if res.Block.ExtraBody != nil {
		if t, ok := asFloatPtr(res.Block.ExtraBody["temperature"]); ok {
			req.Temperature = t
		}
		if m, ok := asIntPtr(res.Block.ExtraBody["max_tokens"]); ok {
			req.MaxTokens = m
		}
	}

	cctx := ctx
	var cancel context.CancelFunc
	timeout := opts.Timeout
	if timeout <= 0 && res.Block.TimeoutSec > 0 {
		timeout = durationSec(res.Block.TimeoutSec)
	}
	if timeout > 0 {
		cctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	out, err := CompleteWithParameterRungs(cctx, client, req, nil)
	if err == nil {
		return CallResult{Content: out.Content, Provider: res.Provider, Model: res.Runtime.Model, APIMode: res.Runtime.APIMode, Runtime: res.Runtime}, nil
	}
	primaryErr := err

	// Fallback chain (skip re-running failed primary)
	if block := res.Block; len(block.FallbackChain) > 0 {
		for i, entry := range block.FallbackChain {
			fb := opts
			fb.TaskBlock = &TaskBlock{
				Provider: first(entry.Provider, "auto"), Model: entry.Model, BaseURL: entry.BaseURL,
				APIKey: entry.APIKey, APIMode: entry.APIMode, TimeoutSec: block.TimeoutSec, ReasoningEffort: block.ReasoningEffort,
			}
			fb.Provider, fb.Model, fb.BaseURL, fb.APIKey, fb.APIMode = fb.TaskBlock.Provider, entry.Model, entry.BaseURL, entry.APIKey, entry.APIMode
			if cr, cerr := Call(ctx, fb); cerr == nil {
				_ = i
				return cr, nil
			}
		}
	}

	// Credential pool rotation
	if rotated, rerr := tryPoolRotation(ctx, opts, res, req, primaryErr); rerr == nil {
		return rotated, nil
	}
	return CallResult{Provider: res.Provider, Model: res.Runtime.Model, APIMode: res.Runtime.APIMode, Runtime: res.Runtime}, primaryErr
}

func tryPoolRotation(ctx context.Context, opts CallOpts, res Resolved, req chatcompletions.Request, primaryErr error) (CallResult, error) {
	if !shouldRotateCredential(primaryErr) {
		return CallResult{}, primaryErr
	}
	hermesHome := home.Dir()
	store := oauth.StoreAt(hermesHome, hermesHome)
	pool, err := store.ReadCredentialPoolFor(res.Provider)
	if err != nil || len(pool) < 2 {
		return CallResult{}, primaryErr
	}
	current := strings.TrimSpace(res.Runtime.APIKey)
	for _, entry := range pool {
		m, ok := entry.(*pyval.Map)
		if !ok || m == nil {
			continue
		}
		key := strings.TrimSpace(pyval.Str(m.M["access_token"]))
		if key == "" {
			key = strings.TrimSpace(pyval.Str(m.M["api_key"]))
		}
		if key == "" || key == current {
			continue
		}
		rt := res.Runtime
		rt.APIKey = key
		client := opts.Client
		if client == nil {
			client = Dial(rt)
		}
		if client == nil {
			continue
		}
		out, err := CompleteWithParameterRungs(ctx, client, req, nil)
		if err == nil {
			return CallResult{Content: out.Content, Provider: res.Provider, Model: rt.Model, APIMode: rt.APIMode, Runtime: rt}, nil
		}
	}
	return CallResult{}, primaryErr
}

func shouldRotateCredential(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	for _, n := range []string{"401", "403", "429", "unauthorized", "forbidden", "rate limit", "quota", "402"} {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}

func asFloatPtr(v any) (*float64, bool) {
	switch t := v.(type) {
	case float64:
		return &t, true
	case int:
		f := float64(t)
		return &f, true
	default:
		return nil, false
	}
}

func asIntPtr(v any) (*int, bool) {
	switch t := v.(type) {
	case int:
		return &t, true
	case int64:
		i := int(t)
		return &i, true
	case float64:
		i := int(t)
		return &i, true
	default:
		return nil, false
	}
}

func durationSec(sec float64) time.Duration {
	return time.Duration(sec * float64(time.Second))
}
