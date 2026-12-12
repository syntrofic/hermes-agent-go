package accountusage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/provider/anthropicmessages"
)

const CodexDefault = "https://chatgpt.com/backend-api/codex"

type Credential struct {
	Token, BaseURL, AccountID string
	// Refresh is scoped to the precise row which issued Token. A refresh
	// failure must not select a different login to answer the same request.
	Refresh func() (string, error)
}

type Client struct {
	Transport http.RoundTripper
	Now       func() time.Time
}
type httpFailure int

func (e httpFailure) Error() string {
	return strings.TrimSpace(fmt.Sprintf("HTTPStatusError: HTTP %d %s", e, http.StatusText(int(e))))
}

func codexURL(base string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		base = CodexDefault
	}
	base = strings.TrimSuffix(base, "/codex")
	if strings.Contains(base, "/backend-api") {
		return base + "/wham/usage"
	}
	return base + "/api/codex/usage"
}

func (c Client) get(ctx context.Context, provider string, cred Credential, address string) (object, error) {
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Scheme != "https" && !(u.Scheme == "http" && (net.ParseIP(u.Hostname()).IsLoopback() || u.Hostname() == "localhost"))) {
		return nil, errors.New("InvalidURL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, errors.New("InvalidURL")
	}
	headers := req.Header
	headers.Set("Authorization", "Bearer "+cred.Token)
	headers.Set("Accept", "application/json")
	timeout := 15 * time.Second
	switch provider {
	case "openai-codex":
		headers.Set("User-Agent", "codex-cli")
		claims := child(oauth.DecodeJWTClaims(cred.Token), "https://api.openai.com/auth")
		id := cred.AccountID
		if id == "" {
			id = cleanText(claims["chatgpt_account_id"])
		}
		if id != "" {
			headers.Set("ChatGPT-Account-ID", id)
		}
		region := cleanText(claims["chatgpt_data_residency"])
		if region == "" {
			region = cleanText(claims["chatgpt_compute_residency"])
		}
		if region != "" {
			headers.Set("x-openai-internal-codex-residency", region)
		}
	case "anthropic":
		headers.Set("User-Agent", "claude-code/2.1.0")
		headers.Set("Content-Type", "application/json")
		headers.Set("anthropic-beta", "oauth-2025-04-20")
	case "openrouter":
		timeout = 10 * time.Second
	}
	// Never print remote status text, response bodies, request paths or errors
	// chosen by a transport. They can contain credentials in arbitrary formats.
	httpClient := http.Client{Transport: c.Transport, Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, e := httpClient.Do(req)
	if e != nil {
		if errors.Is(e, context.DeadlineExceeded) {
			return nil, errors.New("ReadTimeout")
		}
		return nil, errors.New("ConnectError")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, httpFailure(resp.StatusCode)
	}
	body, e := io.ReadAll(io.LimitReader(resp.Body, (4<<20)+1))
	if e != nil || len(body) > 4<<20 {
		return nil, errors.New("ReadError")
	}
	var data object
	if json.Unmarshal(body, &data) != nil {
		return nil, errors.New("JSONDecodeError")
	}
	return data, nil
}

func (c Client) Fetch(ctx context.Context, provider string, cred Credential) (Snapshot, error) {
	var s Snapshot
	switch provider {
	case "openai-codex", "anthropic":
		address := codexURL(cred.BaseURL)
		if provider == "anthropic" {
			address = "https://api.anthropic.com/api/oauth/usage"
			if !anthropicmessages.IsOAuthToken(cred.Token) {
				s = anthropicSnapshot(nil)
				s.Unavailable = "Anthropic account limits are only available for OAuth-backed Claude accounts."
				break
			}
		}
		doc, e := c.get(ctx, provider, cred, address)
		if e == httpFailure(401) && cred.Refresh != nil {
			token, err := cred.Refresh()
			if err == nil && token != "" {
				cred.Token = token
				doc, e = c.get(ctx, provider, cred, address)
			}
		}
		if e != nil {
			return s, e
		}
		if provider == "anthropic" {
			s = anthropicSnapshot(doc)
		} else {
			s = codexSnapshot(doc)
		}
	case "openrouter":
		base := strings.TrimRight(cred.BaseURL, "/")
		credits, e := c.get(ctx, provider, cred, base+"/credits")
		if e != nil {
			return s, e
		}
		// The per-key endpoint is optional. A missing key must not hide credits.
		key, _ := c.get(ctx, provider, cred, base+"/key")
		s = openrouterSnapshot(child(credits, "data"), child(key, "data"))
	default:
		return s, errors.New("UnknownProvider")
	}
	s.Fetched = time.Now().UTC()
	if c.Now != nil {
		s.Fetched = c.Now().UTC()
	}
	if len(cred.Token) >= 5 {
		redact := func(text string) string { return strings.ReplaceAll(text, cred.Token, "***") }
		s.Plan = redact(s.Plan)
		for i := range s.Details {
			s.Details[i] = redact(s.Details[i])
		}
		for i := range s.Windows {
			s.Windows[i].Detail = redact(s.Windows[i].Detail)
		}
	}
	return s, nil
}
