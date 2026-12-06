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
)

// AnthropicTokenState is official _oauth_token_state.
type AnthropicTokenState struct {
	AccessToken  string
	RefreshToken string
	ExpiresAtMs  int64
}

// AnthropicRefreshOpts configures RefreshAnthropicPure.
type AnthropicRefreshOpts struct {
	RefreshToken string
	UseJSON      bool
	Timeout      time.Duration
	// TokenURLs overrides AnthropicOAuthTokenURLs (tests inject httpxtest URLs).
	TokenURLs []string
	HTTP      *http.Client
	Now       time.Time
}

// RefreshAnthropicPure is official refresh_anthropic_oauth_pure: POST refresh_token
// grant to Anthropic token endpoints without mutating credential files.
func RefreshAnthropicPure(ctx context.Context, opt AnthropicRefreshOpts) (AnthropicTokenState, error) {
	var zero AnthropicTokenState
	rt := strings.TrimSpace(opt.RefreshToken)
	if rt == "" {
		return zero, fmt.Errorf("refresh_token is required")
	}
	urls := opt.TokenURLs
	if len(urls) == 0 {
		urls = append([]string{}, AnthropicOAuthTokenURLs...)
	}
	timeout := opt.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	now := opt.Now
	if now.IsZero() {
		now = time.Now()
	}
	var payload []byte
	var contentType string
	if opt.UseJSON {
		b, err := json.Marshal(map[string]string{
			"grant_type": "refresh_token", "refresh_token": rt, "client_id": AnthropicOAuthClientID,
		})
		if err != nil {
			return zero, err
		}
		payload, contentType = b, "application/json"
	} else {
		form := url.Values{}
		form.Set("grant_type", "refresh_token")
		form.Set("refresh_token", rt)
		form.Set("client_id", AnthropicOAuthClientID)
		payload, contentType = []byte(form.Encode()), "application/x-www-form-urlencoded"
	}
	client := opt.HTTP
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}
	var last error
	for _, endpoint := range urls {
		cctx, cancel := context.WithTimeout(ctx, timeout)
		req, err := http.NewRequestWithContext(cctx, http.MethodPost, endpoint, strings.NewReader(string(payload)))
		if err != nil {
			cancel()
			return zero, err
		}
		req.Header.Set("Content-Type", contentType)
		req.Header.Set("User-Agent", AnthropicOAuthTokenUA)
		resp, err := client.Do(req)
		if err != nil {
			cancel()
			last = err
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		cancel()
		if readErr != nil {
			last = readErr
			continue
		}
		if resp.StatusCode >= 400 {
			last = fmt.Errorf("Anthropic token refresh HTTP %d", resp.StatusCode)
			// dead grant: stop trying other endpoints
			if resp.StatusCode == 400 || resp.StatusCode == 401 {
				break
			}
			continue
		}
		var raw map[string]any
		if err := json.Unmarshal(body, &raw); err != nil {
			last = err
			continue
		}
		at, _ := raw["access_token"].(string)
		if strings.TrimSpace(at) == "" {
			last = fmt.Errorf("Anthropic refresh response was missing access_token")
			continue
		}
		nextRT, _ := raw["refresh_token"].(string)
		if strings.TrimSpace(nextRT) == "" {
			nextRT = rt
		}
		expiresIn := 3600
		if v, ok := raw["expires_in"].(float64); ok {
			expiresIn = int(v)
		}
		return AnthropicTokenState{
			AccessToken:  at,
			RefreshToken: nextRT,
			ExpiresAtMs:  now.UnixMilli() + int64(expiresIn)*1000,
		}, nil
	}
	if last == nil {
		last = fmt.Errorf("Anthropic token refresh failed")
	}
	return zero, last
}
