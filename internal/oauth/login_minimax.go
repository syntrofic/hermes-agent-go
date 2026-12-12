package oauth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// LoginMinimaxOpts configures MiniMax OAuth (official _minimax_oauth_login).
type LoginMinimaxOpts struct {
	Observer DeviceObserver
	Store    *Store
	HTTP     *http.Client
	Region   string // "global" (default) or "cn"
	// PortalBaseURL overrides the region portal (tests).
	PortalBaseURL string
	// InferenceBaseURL overrides inference base (tests).
	InferenceBaseURL string
	ClientID         string
	Timeout          time.Duration
	Out              io.Writer
	Clock            DeviceClock
	Cancelled        func() bool
	Now              time.Time
	// FixedPKCE, when set, skips random PKCE (tests).
	FixedVerifier  string
	FixedChallenge string
	FixedState     string
	OpenBrowser    bool // recorded only; this port never opens a browser in tests
}

// LoginMinimax runs MiniMax PKCE + user_code OAuth, polls, and saves auth.json.
func LoginMinimax(ctx context.Context, opt LoginMinimaxOpts) (LoginResult, error) {
	var zero LoginResult
	store := opt.Store
	if store == nil {
		store = DefaultStore()
	}
	region := strings.TrimSpace(opt.Region)
	if region == "" {
		region = "global"
	}
	portal := strings.TrimSpace(opt.PortalBaseURL)
	inference := strings.TrimSpace(opt.InferenceBaseURL)
	if portal == "" || inference == "" {
		if region == "cn" {
			if portal == "" {
				portal = MinimaxOAuthCNPortal
			}
			if inference == "" {
				inference = MinimaxOAuthCNInference
			}
		} else {
			if portal == "" {
				portal = MinimaxOAuthGlobalPortal
			}
			if inference == "" {
				inference = MinimaxOAuthGlobalInference
			}
		}
	}
	portal = strings.TrimRight(portal, "/")
	clientID := firstNonEmpty(opt.ClientID, MinimaxOAuthClientID)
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
		v, c, st := minimaxPKCEPair()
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
	if opt.Out != nil {
		fmt.Fprintf(opt.Out, "Starting Hermes login via MiniMax (%s) OAuth...\n", region)
		fmt.Fprintf(opt.Out, "Portal: %s\n", portal)
	}
	codeData, err := minimaxRequestUserCode(ctx, client, portal, clientID, challenge, state, timeout)
	if err != nil {
		return zero, err
	}
	if opt.Out != nil {
		_, _ = io.WriteString(opt.Out, FormatDeviceInstructions(strOf(codeData["verification_uri"]), strOf(codeData["user_code"])))
		_, _ = io.WriteString(opt.Out, "Waiting for approval...\n")
	}
	expiredIn, _ := asInt(codeData["expired_in"])
	intervalMs, _ := asInt(codeData["interval"])
	nowPrompt := time.Now()
	opt.Observer.prompt(strOf(codeData["verification_uri"]), strOf(codeData["user_code"]), int(minimaxResolveExpiryUnix(expiredIn, nowPrompt)-nowPrompt.Unix()), max(2, intervalMs/1000))
	tokenData, err := minimaxPollToken(ctx, minimaxPollOpts{
		Client: client, Portal: portal, ClientID: clientID,
		UserCode: strOf(codeData["user_code"]), Verifier: verifier,
		ExpiredIn: expiredIn, IntervalMs: intervalMs,
		Clock: opt.Clock, Cancelled: opt.Cancelled, Now: opt.Now, Timeout: timeout,
	})
	if err != nil {
		return zero, err
	}
	now := opt.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	expFields := minimaxExpiryFields(tokenData["expired_in"], now)
	auth := pyval.NewMap()
	auth.Set("provider", "minimax-oauth")
	auth.Set("region", region)
	auth.Set("portal_base_url", portal)
	auth.Set("inference_base_url", inference)
	auth.Set("client_id", clientID)
	auth.Set("scope", MinimaxOAuthScope)
	auth.Set("token_type", firstNonEmpty(strOf(tokenData["token_type"]), "Bearer"))
	auth.Set("access_token", strOf(tokenData["access_token"]))
	auth.Set("refresh_token", strOf(tokenData["refresh_token"]))
	if ru := strOf(tokenData["resource_url"]); ru != "" {
		auth.Set("resource_url", ru)
	}
	auth.Set("token_url", portal+"/oauth/token")
	for k, v := range expFields {
		auth.Set(k, v)
	}
	if err := opt.Observer.save(store, "minimax-oauth", auth); err != nil {
		return zero, err
	}
	if opt.Out != nil {
		_, _ = io.WriteString(opt.Out, "✓ MiniMax OAuth login successful.\n")
		if msg := strOf(tokenData["notification_message"]); msg != "" {
			fmt.Fprintf(opt.Out, "Note from MiniMax: %s\n", msg)
		}
	}
	return LoginResult{Provider: "minimax-oauth", Source: "oauth", BaseURL: inference}, nil
}

func minimaxPKCEPair() (verifier, challenge, state string) {
	verifier = PKCECodeVerifier(64)
	if len(verifier) > 96 {
		verifier = verifier[:96]
	}
	challenge = PKCECodeChallenge(verifier)
	state = PKCECodeVerifier(16)
	return verifier, challenge, state
}

func minimaxRequestUserCode(ctx context.Context, client *http.Client, portal, clientID, challenge, state string, timeout time.Duration) (map[string]any, error) {
	form := url.Values{}
	form.Set("response_type", "code")
	form.Set("client_id", clientID)
	form.Set("scope", MinimaxOAuthScope)
	form.Set("code_challenge", challenge)
	form.Set("code_challenge_method", "S256")
	form.Set("state", state)
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodPost, portal+"/oauth/code", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, NewAuthError(err.Error(), "minimax-oauth", "authorization_failed", false)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("x-request-id", randomHex(16))
	resp, err := client.Do(req)
	if err != nil {
		return nil, NewAuthError(err.Error(), "minimax-oauth", "authorization_failed", false)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		msg := strings.TrimSpace(string(body))
		if msg == "" {
			msg = resp.Status
		}
		return nil, NewAuthError("MiniMax OAuth authorization failed: "+msg, "minimax-oauth", "authorization_failed", false)
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, NewAuthError("MiniMax OAuth authorization returned invalid JSON", "minimax-oauth", "authorization_failed", false)
	}
	for _, field := range []string{"user_code", "verification_uri", "expired_in"} {
		if _, ok := payload[field]; !ok {
			return nil, NewAuthError("MiniMax OAuth response missing field: "+field, "minimax-oauth", "authorization_incomplete", false)
		}
	}
	if strOf(payload["state"]) != state {
		return nil, NewAuthError("MiniMax OAuth state mismatch (possible CSRF).", "minimax-oauth", "state_mismatch", false)
	}
	return payload, nil
}

type minimaxPollOpts struct {
	Client     *http.Client
	Portal     string
	ClientID   string
	UserCode   string
	Verifier   string
	ExpiredIn  int
	IntervalMs int
	Clock      DeviceClock
	Cancelled  func() bool
	Now        time.Time
	Timeout    time.Duration
}

func minimaxPollToken(ctx context.Context, opt minimaxPollOpts) (map[string]any, error) {
	clock := opt.Clock
	if clock == nil {
		clock = realClock{}
	}
	now := opt.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	deadlineUnix := minimaxResolveExpiryUnix(opt.ExpiredIn, now)
	interval := 2.0
	if opt.IntervalMs > 0 {
		interval = float64(opt.IntervalMs) / 1000.0
	}
	if interval < 2.0 {
		interval = 2.0
	}
	start := clock.Monotonic()
	maxWait := deadlineUnix - now.Unix()
	if maxWait < 1 {
		maxWait = 1
	}
	for clock.Monotonic()-start < float64(maxWait) {
		if opt.Cancelled != nil && opt.Cancelled() {
			return nil, NewAuthError("MiniMax OAuth cancelled.", "minimax-oauth", "cancelled", true)
		}
		form := url.Values{}
		form.Set("grant_type", MinimaxOAuthGrantType)
		form.Set("client_id", opt.ClientID)
		form.Set("user_code", opt.UserCode)
		form.Set("code_verifier", opt.Verifier)
		cctx, cancel := context.WithTimeout(ctx, opt.Timeout)
		req, err := http.NewRequestWithContext(cctx, http.MethodPost, opt.Portal+"/oauth/token", strings.NewReader(form.Encode()))
		if err != nil {
			cancel()
			return nil, NewAuthError(err.Error(), "minimax-oauth", "token_exchange_failed", false)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "application/json")
		resp, err := opt.Client.Do(req)
		cancel()
		if err != nil {
			return nil, NewAuthError(err.Error(), "minimax-oauth", "token_exchange_failed", false)
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if resp.StatusCode != 200 {
			msg := strings.TrimSpace(string(body))
			return nil, NewAuthError("MiniMax OAuth error: "+firstNonEmpty(msg, "unknown"), "minimax-oauth", "token_exchange_failed", false)
		}
		var payload map[string]any
		_ = json.Unmarshal(body, &payload)
		status := strOf(payload["status"])
		if status == "error" {
			return nil, NewAuthError("MiniMax OAuth reported an error. Please try again later.", "minimax-oauth", "authorization_denied", true)
		}
		if status == "success" {
			if strOf(payload["access_token"]) == "" || strOf(payload["refresh_token"]) == "" || payload["expired_in"] == nil {
				return nil, NewAuthError("MiniMax OAuth success payload missing required token fields.", "minimax-oauth", "token_incomplete", false)
			}
			return payload, nil
		}
		clock.Sleep(interval)
	}
	return nil, NewAuthError("MiniMax OAuth timed out before authorization completed.", "minimax-oauth", "timeout", true)
}

func minimaxExpiryFields(expiredIn any, now time.Time) map[string]any {
	raw, _ := asInt(expiredIn)
	expUnix := minimaxResolveExpiryUnix(raw, now)
	return map[string]any{
		"obtained_at": UTCNowZ(now),
		"expires_at":  UTCNowZ(time.Unix(expUnix, 0).UTC()),
		"expires_in":  maxInt(0, int(expUnix-now.Unix())),
	}
}

func minimaxResolveExpiryUnix(expiredIn int, now time.Time) int64 {
	nowMs := now.UnixMilli()
	if int64(expiredIn) > nowMs/2 {
		return int64(expiredIn) / 1000
	}
	return now.Unix() + int64(maxInt(1, expiredIn))
}

func asInt(v any) (int, bool) {
	switch t := v.(type) {
	case int:
		return t, true
	case int64:
		return int(t), true
	case float64:
		return int(t), true
	case json.Number:
		i, err := t.Int64()
		return int(i), err == nil
	case string:
		var n int
		_, err := fmt.Sscanf(t, "%d", &n)
		return n, err == nil
	default:
		return 0, false
	}
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
