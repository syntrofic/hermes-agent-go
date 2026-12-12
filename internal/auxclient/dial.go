package auxclient

import (
	"context"

	"github.com/syntrofic/hermes-agent-go/internal/provider"
	"github.com/syntrofic/hermes-agent-go/internal/provider/anthropicmessages"
	"github.com/syntrofic/hermes-agent-go/internal/provider/bedrockconverse"
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/provider/codexresponses"
	"github.com/syntrofic/hermes-agent-go/internal/provider/gemininative"
)

// Completer is the shared oneshot surface used by the agent loop and aux calls.
type Completer interface {
	Complete(ctx context.Context, req chatcompletions.Request) (chatcompletions.Result, error)
}

// Dial builds the Completer for a resolved runtime (same wiring as agent oneshot).
// Unsupported api_modes return nil — callers should treat that as exit-70 territory.
func Dial(rt provider.Runtime) Completer {
	switch {
	case rt.APIMode == provider.APIModeAnthropic:
		return &anthropicmessages.Client{BaseURL: rt.BaseURL, APIKey: rt.APIKey, Headers: rt.Headers}
	case rt.Native == "gemini":
		return &gemininative.Client{BaseURL: rt.BaseURL, APIKey: rt.APIKey, Headers: rt.Headers}
	case rt.APIMode == provider.APIModeResponses:
		return &codexresponses.Client{BaseURL: rt.BaseURL, APIKey: rt.APIKey, Headers: rt.Headers}
	case rt.APIMode == "" || rt.APIMode == provider.APIModeChat:
		return &chatcompletions.Client{BaseURL: rt.BaseURL, APIKey: rt.APIKey, Headers: rt.Headers}
	case rt.APIMode == provider.APIModeBedrock:
		return &bedrockconverse.Client{BaseURL: rt.BaseURL, APIKey: rt.APIKey, Headers: rt.Headers}
	default:
		return nil
	}
}
