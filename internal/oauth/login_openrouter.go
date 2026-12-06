package oauth

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// LoginOpenRouterOpts configures OpenRouter PKCE (headless paste-code subset).
type LoginOpenRouterOpts struct {
	Store *Store
	HTTP  *http.Client
	// AuthURL / KeysURL override production endpoints (httpxtest).
	AuthURL  string
	KeysURL  string
	Timeout  time.Duration
	In       io.Reader // authorization code lines; required in this port
	Out      io.Writer
	Verifier string // fixed PKCE for tests; empty → random
	Now      time.Time
}

// LoginOpenRouter runs headless OpenRouter PKCE: print auth URL, read code, exchange for api key, pool it.
func LoginOpenRouter(ctx context.Context, opt LoginOpenRouterOpts) (LoginResult, error) {
	var zero LoginResult
	store := opt.Store
	if store == nil {
		store = DefaultStore()
	}
	timeout := opt.Timeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	client := opt.HTTP
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}
	verifier := strings.TrimSpace(opt.Verifier)
	if verifier == "" {
		verifier = PKCECodeVerifier(64)
	}
	challenge := PKCECodeChallenge(verifier)
	authBase := firstNonEmpty(opt.AuthURL, OpenRouterAuthURL)
	params := url.Values{}
	params.Set("code_challenge", challenge)
	params.Set("code_challenge_method", "S256")
	params.Set("key_label", "hermes-agent")
	authURL := authBase + "?" + params.Encode()
	if opt.Out != nil {
		_, _ = io.WriteString(opt.Out, "Remote session detected — using OpenRouter's headless flow.\n")
		fmt.Fprintf(opt.Out, "Open this URL in a browser on any machine, authorize, then paste the code shown:\n  %s\n", authURL)
		_, _ = io.WriteString(opt.Out, "Docs: "+OpenRouterOAuthDocsURL+"\n")
	}
	if opt.In == nil {
		return zero, NewAuthError("No authorization code entered.", "openrouter", "openrouter_auth_no_code", false)
	}
	codeBytes, err := io.ReadAll(io.LimitReader(opt.In, 4096))
	if err != nil {
		return zero, NewAuthError("No authorization code entered.", "openrouter", "openrouter_auth_no_code", false)
	}
	code := strings.TrimSpace(string(codeBytes))
	if code == "" {
		return zero, NewAuthError("No authorization code entered.", "openrouter", "openrouter_auth_no_code", false)
	}
	if opt.Out != nil {
		_, _ = io.WriteString(opt.Out, "Exchanging the authorization code for an OpenRouter API key...\n")
	}
	keysURL := firstNonEmpty(opt.KeysURL, OpenRouterAuthKeysURL)
	key, err := openRouterExchangeCode(ctx, client, keysURL, code, verifier, timeout)
	if err != nil {
		return zero, err
	}
	row := pyval.NewMap()
	row.Set("id", "manual:openrouter_oauth")
	row.Set("provider", "openrouter")
	row.Set("source", "oauth")
	row.Set("api_key", key)
	row.Set("label", "OpenRouter OAuth")
	now := opt.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	row.Set("created_at", now.Format(time.RFC3339))
	if _, err := store.WriteCredentialPool("openrouter", []any{row}, WritePoolOptions{}); err != nil {
		return zero, err
	}
	state := pyval.NewMap()
	state.Set("provider", "openrouter")
	state.Set("source", "oauth")
	state.Set("api_key", key)
	if err := store.SaveActiveProviderState("openrouter", state); err != nil {
		return zero, err
	}
	return LoginResult{Provider: "openrouter", Source: "oauth", BaseURL: "https://openrouter.ai/api/v1"}, nil
}

func openRouterExchangeCode(ctx context.Context, client *http.Client, keysURL, code, verifier string, timeout time.Duration) (string, error) {
	body, _ := json.Marshal(map[string]any{
		"code": code, "code_verifier": verifier, "code_challenge_method": "S256",
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, keysURL, bytes.NewReader(body))
	if err != nil {
		return "", NewAuthError(err.Error(), "openrouter", "openrouter_token_exchange_failed", false)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", NewAuthError(fmt.Sprintf("OpenRouter code exchange failed: %v", err), "openrouter", "openrouter_token_exchange_failed", false)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	if resp.StatusCode == 403 {
		return "", NewAuthError(
			"OpenRouter rejected the authorization code (invalid, already used, or older than 10 minutes). Run the login again.",
			"openrouter", "openrouter_token_exchange_denied", true)
	}
	if resp.StatusCode >= 400 {
		detail := strings.TrimSpace(string(raw))
		msg := fmt.Sprintf("OpenRouter code exchange failed (HTTP %d).", resp.StatusCode)
		if detail != "" {
			msg += " Response: " + detail
		}
		return "", NewAuthError(msg, "openrouter", "openrouter_token_exchange_failed", false)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return "", NewAuthError("OpenRouter code exchange returned a non-JSON body.", "openrouter", "openrouter_token_exchange_invalid", false)
	}
	key := strings.TrimSpace(strOf(payload["key"]))
	if key == "" {
		return "", NewAuthError("OpenRouter code exchange response did not include a 'key'.", "openrouter", "openrouter_token_exchange_invalid", false)
	}
	return key, nil
}
