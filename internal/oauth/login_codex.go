package oauth

import (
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

// LoginCodexOpts configures OpenAI Codex device-code login (official _codex_device_code_login).
type LoginCodexOpts struct {
	Observer DeviceObserver
	Store    *Store
	HTTP     *http.Client
	// Issuer overrides CodexOAuthIssuer (tests).
	Issuer string
	// TokenURL overrides CodexOAuthTokenURL (tests).
	TokenURL  string
	ClientID  string
	Timeout   time.Duration
	Out       io.Writer
	Clock     DeviceClock
	Cancelled func() bool
	Now       time.Time
	BaseURL   string
}

// LoginCodex runs the Codex device-auth flow (usercode → poll → token exchange) and saves auth.json.
func LoginCodex(ctx context.Context, opt LoginCodexOpts) (LoginResult, error) {
	var zero LoginResult
	store := opt.Store
	if store == nil {
		store = DefaultStore()
	}
	issuer := strings.TrimRight(firstNonEmpty(opt.Issuer, CodexOAuthIssuer), "/")
	clientID := firstNonEmpty(opt.ClientID, CodexOAuthClientID)
	tokenURL := firstNonEmpty(opt.TokenURL, CodexOAuthTokenURL)
	timeout := opt.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	client := opt.HTTP
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}
	deviceData, err := codexRequestDeviceCode(ctx, client, issuer, clientID, timeout)
	if err != nil {
		return zero, err
	}
	userCode := strOf(deviceData["user_code"])
	deviceAuthID := strOf(deviceData["device_auth_id"])
	interval, _ := asInt(deviceData["interval"])
	if interval < 3 {
		interval = 3
	}
	opt.Observer.prompt(issuer+"/codex/device", userCode, 900, interval)
	if opt.Out != nil {
		fmt.Fprintf(opt.Out, "To continue, follow these steps:\n\n")
		fmt.Fprintf(opt.Out, "  1. Open this URL in your browser:\n")
		fmt.Fprintf(opt.Out, "     %s/codex/device\n\n", issuer)
		fmt.Fprintf(opt.Out, "  2. Enter this code:\n")
		fmt.Fprintf(opt.Out, "     %s\n\n", userCode)
		fmt.Fprintf(opt.Out, "Waiting for sign-in... (press Ctrl+C to cancel)\n")
	}
	codeResp, err := codexPollAuthorizationCode(ctx, codexPollOpts{
		Client: client, Issuer: issuer, DeviceAuthID: deviceAuthID, UserCode: userCode,
		Interval: interval, Clock: opt.Clock, Cancelled: opt.Cancelled, Timeout: timeout,
	})
	if err != nil {
		return zero, err
	}
	tokens, err := codexExchangeAuthorizationCode(ctx, client, issuer, clientID, tokenURL, codeResp, timeout)
	if err != nil {
		return zero, err
	}
	now := opt.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	base := firstNonEmpty(opt.BaseURL, DefaultCodexBaseURL)
	tok := pyval.NewMap()
	tok.Set("access_token", strOf(tokens["access_token"]))
	tok.Set("refresh_token", strOf(tokens["refresh_token"]))
	state := pyval.NewMap()
	state.Set("tokens", tok)
	state.Set("base_url", base)
	state.Set("last_refresh", UTCNowZ(now))
	state.Set("auth_mode", "chatgpt")
	state.Set("source", "device-code")
	if err := opt.Observer.save(store, "openai-codex", state); err != nil {
		return zero, err
	}
	return LoginResult{Provider: "openai-codex", Source: "device-code", BaseURL: base}, nil
}

func codexRequestDeviceCode(ctx context.Context, client *http.Client, issuer, clientID string, timeout time.Duration) (map[string]any, error) {
	body, _ := json.Marshal(map[string]string{"client_id": clientID})
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodPost, issuer+"/api/accounts/deviceauth/usercode", strings.NewReader(string(body)))
	if err != nil {
		return nil, NewAuthError(err.Error(), "openai-codex", "device_code_request_failed", false)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, NewAuthError(err.Error(), "openai-codex", "device_code_request_failed", false)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		return nil, NewAuthError(fmt.Sprintf("Device code request returned status %d.", resp.StatusCode), "openai-codex", "device_code_request_error", false)
	}
	var deviceData map[string]any
	if err := json.Unmarshal(raw, &deviceData); err != nil {
		return nil, NewAuthError("Device code response invalid JSON.", "openai-codex", "device_code_incomplete", false)
	}
	iv, ok := asInt(deviceData["interval"])
	if !ok {
		iv = 5
	}
	deviceData["interval"] = maxInt(3, iv)
	if strOf(deviceData["user_code"]) == "" || strOf(deviceData["device_auth_id"]) == "" {
		return nil, NewAuthError("Device code response missing required fields.", "openai-codex", "device_code_incomplete", false)
	}
	return deviceData, nil
}

type codexPollOpts struct {
	Client       *http.Client
	Issuer       string
	DeviceAuthID string
	UserCode     string
	Interval     int
	Clock        DeviceClock
	Cancelled    func() bool
	Timeout      time.Duration
}

func codexPollAuthorizationCode(ctx context.Context, opt codexPollOpts) (map[string]any, error) {
	clock := opt.Clock
	if clock == nil {
		clock = realClock{}
	}
	start := clock.Monotonic()
	maxWait := 15 * 60.0
	for clock.Monotonic()-start < maxWait {
		if opt.Cancelled != nil && opt.Cancelled() {
			return nil, NewAuthError("Login cancelled.", "openai-codex", "cancelled", true)
		}
		clock.Sleep(float64(opt.Interval))
		body, _ := json.Marshal(map[string]string{
			"device_auth_id": opt.DeviceAuthID, "user_code": opt.UserCode,
		})
		cctx, cancel := context.WithTimeout(ctx, opt.Timeout)
		req, err := http.NewRequestWithContext(cctx, http.MethodPost, opt.Issuer+"/api/accounts/deviceauth/token", strings.NewReader(string(body)))
		if err != nil {
			cancel()
			return nil, NewAuthError(err.Error(), "openai-codex", "device_code_poll_error", false)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		resp, err := opt.Client.Do(req)
		cancel()
		if err != nil {
			return nil, NewAuthError(fmt.Sprintf("Device auth polling request failed: %v", err), "openai-codex", "device_code_poll_error", false)
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if resp.StatusCode == 200 {
			var codeResp map[string]any
			if err := json.Unmarshal(raw, &codeResp); err != nil {
				return nil, NewAuthError("Device auth poll returned invalid JSON.", "openai-codex", "device_code_poll_error", false)
			}
			return codeResp, nil
		}
		if resp.StatusCode == 403 || resp.StatusCode == 404 {
			continue
		}
		return nil, NewAuthError(fmt.Sprintf("Device auth polling returned status %d.", resp.StatusCode), "openai-codex", "device_code_poll_error", false)
	}
	return nil, NewAuthError("Login timed out after 15 minutes.", "openai-codex", "device_code_timeout", true)
}

func codexExchangeAuthorizationCode(ctx context.Context, client *http.Client, issuer, clientID, tokenURL string, codeResp map[string]any, timeout time.Duration) (map[string]any, error) {
	authorizationCode := strOf(codeResp["authorization_code"])
	codeVerifier := strOf(codeResp["code_verifier"])
	if authorizationCode == "" || codeVerifier == "" {
		return nil, NewAuthError("Device auth response missing authorization_code or code_verifier.", "openai-codex", "device_code_incomplete_exchange", false)
	}
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", authorizationCode)
	form.Set("redirect_uri", issuer+"/deviceauth/callback")
	form.Set("client_id", clientID)
	form.Set("code_verifier", codeVerifier)
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, NewAuthError(err.Error(), "openai-codex", "token_exchange_failed", false)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, NewAuthError(err.Error(), "openai-codex", "token_exchange_failed", false)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		return nil, NewAuthError(fmt.Sprintf("Token exchange returned status %d.", resp.StatusCode), "openai-codex", "token_exchange_error", false)
	}
	var tokens map[string]any
	if err := json.Unmarshal(raw, &tokens); err != nil {
		return nil, NewAuthError("Token exchange returned invalid JSON.", "openai-codex", "token_exchange_failed", false)
	}
	if strOf(tokens["access_token"]) == "" {
		return nil, NewAuthError("Token exchange did not return an access_token.", "openai-codex", "token_exchange_no_access_token", false)
	}
	return tokens, nil
}
