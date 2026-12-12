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

// LoginXAIOpts configures the xAI device-code login (official _xai_oauth_device_code_login).
type LoginXAIOpts struct {
	Observer DeviceObserver
	Store    *Store
	HTTP     *http.Client
	// DeviceCodeURL overrides XaioAuthDeviceCodeURL (tests).
	DeviceCodeURL string
	// TokenURL overrides discovery token_endpoint (tests). When empty, DiscoveryURL is fetched.
	TokenURL string
	// DiscoveryURL overrides XAI_OAUTH_DISCOVERY_URL (tests). Ignored when TokenURL is set.
	DiscoveryURL string
	Timeout      time.Duration
	// Out receives device instructions (official stdout). nil → discarded.
	Out io.Writer
	// Clock for PollDeviceToken tests.
	Clock DeviceClock
	// Cancelled ends the poll early.
	Cancelled   func() bool
	Now         time.Time
	OpenBrowser bool // recorded only; this port never opens a browser in tests
}

// LoginResult is the persisted credential summary (no secrets in String()).
type LoginResult struct {
	Provider string
	Source   string
	BaseURL  string
}

// LoginXAI runs xAI OAuth device-code login, polls for tokens, and saves auth.json.
// Network endpoints are injectable for httpxtest; never logs tokens.
func LoginXAI(ctx context.Context, opt LoginXAIOpts) (LoginResult, error) {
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
	deviceURL := firstNonEmpty(opt.DeviceCodeURL, XaioAuthDeviceCodeURL)
	dc, err := RequestDeviceCode(ctx, RequestDeviceCodeOpts{
		URL: deviceURL, ClientID: XaioAuthClientID, Scope: XaioAuthScope,
		Timeout: timeout, HTTP: client,
	})
	if err != nil {
		return zero, NewAuthError(err.Error(), "xai-oauth", "device_code_request_failed", false)
	}
	opt.Observer.prompt(dc.VerificationURL(), dc.UserCode, dc.ExpiresIn, dc.Interval)
	if opt.Out != nil {
		_, _ = io.WriteString(opt.Out, FormatDeviceInstructions(dc.VerificationURL(), dc.UserCode))
		fmt.Fprintf(opt.Out, "Waiting for approval (polling every %ds)...\n", maxInt(1, dc.Interval))
	}
	tokenURL := strings.TrimSpace(opt.TokenURL)
	if tokenURL == "" {
		discURL := firstNonEmpty(opt.DiscoveryURL, XaioAuthIssuer+"/.well-known/openid-configuration")
		tokenURL, err = fetchOIDCTokenEndpoint(ctx, client, discURL, timeout)
		if err != nil {
			return zero, NewAuthError(err.Error(), "xai-oauth", "xai_discovery_failed", false)
		}
	}
	payload, err := PollDeviceToken(DevicePollOptions{
		ExpiresIn:    dc.ExpiresIn,
		PollInterval: dc.Interval,
		Clock:        opt.Clock,
		Cancelled:    opt.Cancelled,
		Post: func() (*http.Response, error) {
			form := url.Values{}
			form.Set("grant_type", DeviceCodeGrantType)
			form.Set("client_id", XaioAuthClientID)
			form.Set("device_code", dc.DeviceCode)
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
			if err != nil {
				return nil, err
			}
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("Accept", "application/json")
			return client.Do(req)
		},
		ValidateSuccess: func(m map[string]any) error {
			if strings.TrimSpace(strOf(m["access_token"])) == "" {
				return NewAuthError("xAI device-code token response did not include an access_token.", "xai-oauth", "xai_device_token_invalid", false)
			}
			if strings.TrimSpace(strOf(m["refresh_token"])) == "" {
				return NewAuthError("xAI device-code token response did not include a refresh_token.", "xai-oauth", "xai_device_token_invalid", false)
			}
			return nil
		},
		OnError: func(_ *http.Response, errPayload map[string]any) error {
			desc := firstNonEmpty(strOf(errPayload["error_description"]), strOf(errPayload["error"]), "token polling failed")
			return NewAuthError("xAI device-code token polling failed: "+desc, "xai-oauth", "xai_device_token_failed", false)
		},
		OnNonJSONError: func(_ *http.Response) error {
			return NewAuthError("xAI device-code token polling returned a non-JSON error response.", "xai-oauth", "xai_device_token_failed", false)
		},
		OnTimeout: func() error {
			return NewAuthError("Timed out waiting for xAI device authorization.", "xai-oauth", "device_code_timeout", true)
		},
	})
	if err != nil {
		return zero, err
	}
	now := opt.Now
	if now.IsZero() {
		now = time.Now()
	}
	at := strOf(payload["access_token"])
	rt := strOf(payload["refresh_token"])
	tokens := pyval.NewMap()
	tokens.Set("access_token", at)
	tokens.Set("refresh_token", rt)
	tokens.Set("token_type", firstNonEmpty(strOf(payload["token_type"]), "Bearer"))
	state := pyval.NewMap()
	state.Set("tokens", tokens)
	state.Set("auth_mode", "oauth_device_code")
	state.Set("base_url", DefaultXaiOAuthBaseURL)
	state.Set("last_refresh", UTCNowZ(now))
	state.Set("source", "oauth-device-code")
	if err := opt.Observer.save(store, "xai-oauth", state); err != nil {
		return zero, err
	}
	return LoginResult{Provider: "xai-oauth", Source: "oauth-device-code", BaseURL: DefaultXaiOAuthBaseURL}, nil
}

func fetchOIDCTokenEndpoint(ctx context.Context, client *http.Client, discoveryURL string, timeout time.Duration) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, discoveryURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("OIDC discovery returned status %d", resp.StatusCode)
	}
	var raw map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&raw); err != nil {
		return "", fmt.Errorf("OIDC discovery invalid JSON: %w", err)
	}
	ep, _ := raw["token_endpoint"].(string)
	if strings.TrimSpace(ep) == "" {
		return "", fmt.Errorf("OIDC discovery missing token_endpoint")
	}
	return ep, nil
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
