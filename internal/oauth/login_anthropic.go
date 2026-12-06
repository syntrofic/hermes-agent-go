package oauth

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

const anthropicAuthorizeURL = "https://claude.ai/oauth/authorize"

// LoginAnthropicOpts configures Hermes-native Anthropic OAuth PKCE (official run_hermes_oauth_login_pure).
type LoginAnthropicOpts struct {
	Store *Store
	HTTP  *http.Client
	// TokenURLs overrides AnthropicOAuthTokenURLs (tests).
	TokenURLs []string
	Timeout   time.Duration
	Out       io.Writer
	// In supplies the authorization code line (tests). When nil, reads os.Stdin.
	In io.Reader
	// FixedPKCE for deterministic tests.
	FixedVerifier  string
	FixedChallenge string
	FixedState     string
	Now            time.Time
	OpenBrowser    bool // recorded only; tests never open a browser
}

// LoginAnthropic runs the paste-code PKCE flow, writes ~/.hermes/.anthropic_oauth.json,
// seeds the anthropic credential pool (manual:hermes_pkce), and activates the provider.
func LoginAnthropic(ctx context.Context, opt LoginAnthropicOpts) (LoginResult, error) {
	var zero LoginResult
	store := opt.Store
	if store == nil {
		store = DefaultStore()
	}
	timeout := opt.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	client := opt.HTTP
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}
	verifier, challenge, state := opt.FixedVerifier, opt.FixedChallenge, opt.FixedState
	if verifier == "" || challenge == "" || state == "" {
		v := PKCECodeVerifier(64)
		c := PKCECodeChallenge(v)
		st := PKCECodeVerifier(32)
		if verifier == "" {
			verifier = v
		}
		if challenge == "" {
			challenge = c
		}
		if state == "" {
			state = st
		}
	}
	params := url.Values{}
	params.Set("code", "true")
	params.Set("client_id", AnthropicOAuthClientID)
	params.Set("response_type", "code")
	params.Set("redirect_uri", AnthropicOAuthRedirectURI)
	params.Set("scope", AnthropicOAuthScopes)
	params.Set("code_challenge", challenge)
	params.Set("code_challenge_method", "S256")
	params.Set("state", state)
	authURL := anthropicAuthorizeURL + "?" + params.Encode()
	if opt.Out != nil {
		fmt.Fprint(opt.Out, formatAnthropicAuthInstructions(authURL))
	}
	in := opt.In
	if in == nil {
		in = os.Stdin
	}
	codeLine, err := readAuthCodeLine(in)
	if err != nil {
		return zero, err
	}
	if codeLine == "" {
		return zero, NewAuthError("No code entered.", "anthropic", "oauth_code_missing", true)
	}
	code, receivedState := splitAuthCode(codeLine)
	if receivedState != state {
		return zero, NewAuthError("OAuth state mismatch — possible CSRF, aborting", "anthropic", "oauth_state_mismatch", true)
	}
	urls := opt.TokenURLs
	if len(urls) == 0 {
		urls = append([]string{}, AnthropicOAuthTokenURLs...)
	}
	payload, _ := json.Marshal(map[string]string{
		"grant_type": "authorization_code", "client_id": AnthropicOAuthClientID,
		"code": code, "state": receivedState, "redirect_uri": AnthropicOAuthRedirectURI,
		"code_verifier": verifier,
	})
	var result map[string]any
	var last error
	for _, endpoint := range urls {
		cctx, cancel := context.WithTimeout(ctx, timeout)
		req, err := http.NewRequestWithContext(cctx, http.MethodPost, endpoint, strings.NewReader(string(payload)))
		if err != nil {
			cancel()
			return zero, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", AnthropicOAuthTokenUA)
		resp, err := client.Do(req)
		cancel()
		if err != nil {
			last = err
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if resp.StatusCode >= 400 {
			last = fmt.Errorf("token exchange HTTP %d", resp.StatusCode)
			continue
		}
		if err := json.Unmarshal(body, &result); err != nil {
			last = err
			continue
		}
		if strOf(result["access_token"]) != "" {
			last = nil
			break
		}
		last = fmt.Errorf("No access token in response.")
	}
	if last != nil {
		return zero, NewAuthError("Token exchange failed: "+last.Error(), "anthropic", "token_exchange_failed", true)
	}
	if strOf(result["access_token"]) == "" {
		return zero, NewAuthError("No access token in response.", "anthropic", "token_exchange_no_access_token", true)
	}
	now := opt.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	expiresIn, _ := asInt(result["expires_in"])
	if expiresIn <= 0 {
		expiresIn = 3600
	}
	at := strOf(result["access_token"])
	rt := firstNonEmpty(strOf(result["refresh_token"]), "")
	expiresAtMs := now.UnixMilli() + int64(expiresIn)*1000

	oauthPath := filepath.Join(filepath.Dir(store.Path), ".anthropic_oauth.json")
	if err := SavePrivateJSON(oauthPath, map[string]any{
		"accessToken": at, "refreshToken": rt, "expiresAt": int64(expiresAtMs),
	}); err != nil {
		return zero, err
	}

	row := pyval.NewMap()
	row.Set("id", "hermes_pkce")
	row.Set("access_token", at)
	row.Set("refresh_token", rt)
	row.Set("expires_at_ms", int64(expiresAtMs))
	row.Set("source", "manual:hermes_pkce")
	row.Set("base_url", "https://api.anthropic.com")
	if _, err := store.WriteCredentialPool("anthropic", []any{row}, WritePoolOptions{}); err != nil {
		return zero, err
	}
	stateMap := pyval.NewMap()
	stateMap.Set("access_token", at)
	stateMap.Set("refresh_token", rt)
	stateMap.Set("expires_at_ms", int64(expiresAtMs))
	stateMap.Set("source", "hermes_pkce")
	stateMap.Set("base_url", "https://api.anthropic.com")
	if err := store.SaveActiveProviderState("anthropic", stateMap); err != nil {
		return zero, err
	}
	if opt.Out != nil {
		_, _ = io.WriteString(opt.Out, "✓ Anthropic OAuth login successful.\n")
	}
	return LoginResult{Provider: "anthropic", Source: "hermes_pkce", BaseURL: "https://api.anthropic.com"}, nil
}

func formatAnthropicAuthInstructions(authURL string) string {
	return strings.Join([]string{
		"",
		"Authorize Hermes with your Claude Pro/Max subscription.",
		"",
		"╭─ Claude Pro/Max Authorization ────────────────────╮",
		"│                                                   │",
		"│  Open this link in your browser:                  │",
		"╰───────────────────────────────────────────────────╯",
		"",
		"  " + authURL,
		"",
		"After authorizing, you'll see a code. Paste it below.",
		"",
		"Authorization code: ",
	}, "\n")
}

func readAuthCodeLine(r io.Reader) (string, error) {
	buf := make([]byte, 0, 256)
	tmp := make([]byte, 1)
	for {
		n, err := r.Read(tmp)
		if n > 0 {
			if tmp[0] == '\n' {
				break
			}
			if tmp[0] != '\r' {
				buf = append(buf, tmp[0])
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		if len(buf) > 8192 {
			break
		}
	}
	return strings.TrimSpace(string(buf)), nil
}

func splitAuthCode(line string) (code, state string) {
	parts := strings.SplitN(line, "#", 2)
	code = strings.TrimSpace(parts[0])
	if len(parts) > 1 {
		state = strings.TrimSpace(parts[1])
	}
	return code, state
}
