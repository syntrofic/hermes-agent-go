// Package bedrockconverse is the G0 Bedrock Completer surface.
//
// Official Converse (boto3) remains leftover. When Runtime.BaseURL is set to an
// OpenAI-compatible Bedrock Mantle endpoint, requests go through chatcompletions.
// Otherwise Complete returns a clear unsupported error (Dial still succeeds so
// decorate()/auxclient can recognize bedrock_converse).
package bedrockconverse

import (
	"context"
	"fmt"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
)

// Client is Dial's Completer for api_mode=bedrock_converse.
type Client struct {
	BaseURL string
	APIKey  string
	Headers map[string]string
	// Inner overrides the Mantle chat client (tests).
	Inner interface {
		Complete(ctx context.Context, req chatcompletions.Request) (chatcompletions.Result, error)
	}
}

// Complete runs Mantle chat when BaseURL is set; otherwise reports Converse leftover.
func (c *Client) Complete(ctx context.Context, req chatcompletions.Request) (chatcompletions.Result, error) {
	base := strings.TrimSpace(c.BaseURL)
	if base == "" {
		return chatcompletions.Result{}, fmt.Errorf("bedrock_converse: boto3 Converse client not ported yet; set an OpenAI-compatible Bedrock Mantle base_url to use the chat path")
	}
	inner := c.Inner
	if inner == nil {
		inner = &chatcompletions.Client{BaseURL: base, APIKey: c.APIKey, Headers: c.Headers}
	}
	return inner.Complete(ctx, req)
}
