package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Login helpers read until EOF. End the input after the first code so a
// terminal user can submit with Return and a menu can retain subsequent input.
type authCodeReader struct{ io.Reader }

func (r authCodeReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if i := bytes.IndexByte(p[:n], '\n'); i >= 0 {
		return i, io.EOF
	}
	return n, err
}

var authOpenRouterKeysURL string
var authNousPortal = oauth.DefaultNousPortalURL

func authOAuthLogin(c *Ctx, name string) (*pyval.Map, *pyval.Map, error) {
	// Login routines save their result as active. Stage it privately so adding
	// an account never replaces the currently selected grant or its siblings.
	temp, err := os.MkdirTemp("", "hermes-auth-*")
	if err != nil {
		return nil, nil, err
	}
	defer os.RemoveAll(temp)
	store := oauth.StoreAt(temp, temp)
	client := authGrantClient()
	ctx := context.Background()
	var timeout time.Duration
	switch v := c.Args["timeout"].(type) {
	case float64:
		timeout = time.Duration(v * float64(time.Second))
	case int:
		timeout = time.Duration(v) * time.Second
	case int64:
		timeout = time.Duration(v) * time.Second
	}
	var result oauth.LoginResult
	var source string
	switch name {
	case "openrouter":
		source = "manual:openrouter_pkce"
		result, err = oauth.LoginOpenRouter(ctx, oauth.LoginOpenRouterOpts{Store: store, HTTP: client, Timeout: timeout, Out: c.Stdout, In: authCodeReader{c.Stdin}, KeysURL: authOpenRouterKeysURL})
	case "anthropic":
		source = "manual:hermes_pkce"
		result, err = oauth.LoginAnthropic(ctx, oauth.LoginAnthropicOpts{Store: store, HTTP: client, Timeout: timeout, Out: c.Stdout, In: authCodeReader{c.Stdin}})
	case "openai-codex":
		source = "manual:device_code"
		result, err = oauth.LoginCodex(ctx, oauth.LoginCodexOpts{Store: store, HTTP: client, Timeout: timeout, Out: c.Stdout})
	case "xai-oauth":
		source = "manual:device_code"
		result, err = oauth.LoginXAI(ctx, oauth.LoginXAIOpts{Store: store, HTTP: client, Timeout: timeout, Out: c.Stdout})
	case "minimax-oauth":
		source = "manual:minimax_oauth"
		result, err = oauth.LoginMinimax(ctx, oauth.LoginMinimaxOpts{Store: store, HTTP: client, Timeout: timeout, Out: c.Stdout})
	case "nous":
		source = "device_code"
		portal := strArg(c, "portal_url")
		if portal == "" {
			portal = authNousPortal
		}
		scope := strArg(c, "scope")
		if scope == "" {
			scope = "inference:invoke"
		}
		result, err = oauth.LoginNous(ctx, oauth.LoginNousOpts{Store: store, HTTP: client, Timeout: timeout, Out: c.Stdout, PortalBaseURL: portal, InferenceBaseURL: strArg(c, "inference_url"), ClientID: strArg(c, "client_id"), Scope: scope})
	case "qwen-oauth":
		source = "manual:qwen_cli"
		result, err = oauth.LoginQwen(oauth.LoginQwenOpts{Store: store, Out: c.Stdout})
		if err != nil {
			return nil, nil, err
		}
	default:
		return nil, nil, errors.New("Unsupported OAuth provider.")
	}
	if err != nil {
		return nil, nil, fmt.Errorf("%s OAuth login failed.", name)
	}
	state, err := store.ProviderState(name)
	if err != nil {
		return nil, nil, err
	}
	if state == nil {
		return nil, nil, fmt.Errorf("%s login did not return credentials.", name)
	}
	tokens, _ := state.M["tokens"].(*pyval.Map)
	if tokens == nil {
		tokens = state
	}
	token, kind := authString(tokens, "access_token"), "oauth"
	if name == "openrouter" {
		token, kind = authString(tokens, "api_key"), "api_key"
	}
	if token == "" {
		return nil, nil, fmt.Errorf("%s login did not return an access token.", name)
	}
	row := pyval.NewMap()
	row.Set("access_token", token)
	row.Set("auth_type", kind)
	row.Set("source", source)
	row.Set("base_url", result.BaseURL)
	if value := authString(tokens, "refresh_token"); value != "" {
		row.Set("refresh_token", value)
	}
	for _, k := range []string{"last_refresh", "expires_at", "expires_at_ms", "region"} {
		if v := state.M[k]; v != nil {
			row.Set(k, v)
		}
	}
	return row, state, nil
}
