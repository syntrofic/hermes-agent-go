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

// FormRefreshOpts is a shared refresh_token grant (form-urlencoded).
type FormRefreshOpts struct {
	TokenURL     string
	ClientID     string
	RefreshToken string
	Timeout      time.Duration
	// HTTP, when set, is used instead of http.DefaultClient (tests inject httpxtest transport).
	HTTP *http.Client
	// Extra form fields (optional).
	Extra url.Values
	// UserAgent overrides the request UA when non-empty.
	UserAgent string
}

// FormRefreshResult is the JSON token-endpoint payload plus normalized fields.
type FormRefreshResult struct {
	AccessToken  string
	RefreshToken string
	ExpiresIn    int
	Raw          map[string]any
}

// RefreshForm posts grant_type=refresh_token and returns the new tokens.
// Never logs the refresh or access token.
func RefreshForm(ctx context.Context, opt FormRefreshOpts) (FormRefreshResult, error) {
	var zero FormRefreshResult
	rt := strings.TrimSpace(opt.RefreshToken)
	if rt == "" {
		return zero, fmt.Errorf("refresh_token is required")
	}
	if strings.TrimSpace(opt.TokenURL) == "" {
		return zero, fmt.Errorf("token URL is required")
	}
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", rt)
	if cid := strings.TrimSpace(opt.ClientID); cid != "" {
		form.Set("client_id", cid)
	}
	for k, vs := range opt.Extra {
		for _, v := range vs {
			form.Set(k, v)
		}
	}
	timeout := opt.Timeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodPost, opt.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return zero, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if ua := strings.TrimSpace(opt.UserAgent); ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	client := opt.HTTP
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return zero, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return zero, err
	}
	if resp.StatusCode >= 400 {
		return zero, fmt.Errorf("oauth refresh HTTP %d", resp.StatusCode)
	}
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return zero, fmt.Errorf("oauth refresh invalid JSON: %w", err)
	}
	at, _ := raw["access_token"].(string)
	if strings.TrimSpace(at) == "" {
		return zero, fmt.Errorf("oauth refresh response missing access_token")
	}
	nextRT, _ := raw["refresh_token"].(string)
	if strings.TrimSpace(nextRT) == "" {
		nextRT = rt
	}
	expiresIn := 3600
	switch v := raw["expires_in"].(type) {
	case float64:
		expiresIn = int(v)
	case json.Number:
		if n, err := v.Int64(); err == nil {
			expiresIn = int(n)
		}
	}
	return FormRefreshResult{AccessToken: at, RefreshToken: nextRT, ExpiresIn: expiresIn, Raw: raw}, nil
}
