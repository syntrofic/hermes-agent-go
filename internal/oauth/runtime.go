package oauth

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// RuntimeCreds is the subset returned by official resolve_*_runtime_credentials.
type RuntimeCreds struct {
	Provider string
	APIKey   string
	BaseURL  string
	Source   string
	APIMode  string // optional hint for provider.Resolve
	// Expiry fields (opaque to callers; used for refresh decisions).
	ExpiresAt   string
	ExpiresAtMs int64
	LastRefresh string
}

// RuntimeOpts configures ResolveRuntimeCredentials.
type RuntimeOpts struct {
	Store *Store
	// ForceRefresh refreshes even when the access token looks fresh.
	ForceRefresh bool
	// HTTP is injected for refresh POSTs (httpxtest).
	HTTP *http.Client
	// TokenURL overrides the provider's refresh URL (tests).
	TokenURL string
	// Now overrides the clock.
	Now     time.Time
	Context context.Context
}

// ResolveRuntimeCredentials loads auth.json state for an OAuth provider and
// optionally refreshes. Providers: nous, openai-codex, qwen-oauth, xai-oauth,
// minimax-oauth. Missing/unusable state returns AuthError with ReloginRequired.
func ResolveRuntimeCredentials(provider string, opt RuntimeOpts) (RuntimeCreds, error) {
	var zero RuntimeCreds
	p := strings.TrimSpace(provider)
	store := opt.Store
	if store == nil {
		store = DefaultStore()
	}
	ctx := opt.Context
	if ctx == nil {
		ctx = context.Background()
	}
	now := opt.Now
	if now.IsZero() {
		now = time.Now()
	}
	state, err := store.ProviderState(p)
	if err != nil {
		return zero, err
	}
	if state == nil || !truthy(state) {
		return zero, NewAuthError(
			fmt.Sprintf("Hermes is not logged into %s.", p), p, p+"_auth_missing", true)
	}

	switch p {
	case "nous":
		return resolveNous(ctx, store, state, opt, now)
	case "openai-codex", "codex", "chatgpt":
		return resolveCodex(ctx, store, state, opt, now)
	case "qwen-oauth":
		return resolveQwen(ctx, store, state, opt, now)
	case "xai-oauth", "grok-oauth", "x-ai-oauth":
		return resolveXai(ctx, store, state, opt, now)
	case "minimax-oauth":
		return resolveMinimax(ctx, store, state, opt, now)
	default:
		return zero, NewAuthError(
			fmt.Sprintf("%s: OAuth runtime resolve not implemented", p), p, "oauth_unimplemented", false)
	}
}

func resolveNous(ctx context.Context, store *Store, state *pyval.Map, opt RuntimeOpts, now time.Time) (RuntimeCreds, error) {
	at := strOf(state.M["access_token"])
	rt := strOf(state.M["refresh_token"])
	base := firstNonEmpty(strOf(state.M["inference_base_url"]), DefaultNousInferenceURL)
	if needsRefresh(state.M["expires_at"], 0, now) || opt.ForceRefresh {
		if rt == "" {
			return RuntimeCreds{}, NewAuthError("Nous refresh token missing.", "nous", "nous_refresh_token_missing", true)
		}
		tokenURL := firstNonEmpty(opt.TokenURL, strOf(state.M["token_url"]), strings.TrimRight(strOf(state.M["portal_base_url"]), "/")+"/api/oauth/token")
		if tokenURL == "" || tokenURL == "/oauth/token" {
			tokenURL = firstNonEmpty(opt.TokenURL, DefaultNousPortalURL+"/api/oauth/token")
		}
		ref, err := RefreshForm(ctx, FormRefreshOpts{
			TokenURL: tokenURL, RefreshToken: rt, ClientID: strOf(state.M["client_id"]),
			HTTP: opt.HTTP, Timeout: 15 * time.Second,
		})
		if err != nil {
			return RuntimeCreds{}, NewAuthError(err.Error(), "nous", "nous_refresh_failed", false)
		}
		at, rt = ref.AccessToken, ref.RefreshToken
		state.Set("access_token", at)
		state.Set("refresh_token", rt)
		state.Set("expires_at", UTCNowZ(now.Add(time.Duration(ref.ExpiresIn)*time.Second)))
		_ = store.SaveActiveProviderState("nous", state)
	}
	if at == "" {
		return RuntimeCreds{}, NewAuthError("Nous access token missing.", "nous", "nous_auth_missing", true)
	}
	return RuntimeCreds{Provider: "nous", APIKey: at, BaseURL: strings.TrimRight(base, "/"), Source: "portal", APIMode: "chat_completions", ExpiresAt: strOf(state.M["expires_at"])}, nil
}

func resolveCodex(ctx context.Context, store *Store, state *pyval.Map, opt RuntimeOpts, now time.Time) (RuntimeCreds, error) {
	tokens := mapAtTokens(state)
	at := strOf(tokens.M["access_token"])
	rt := strOf(tokens.M["refresh_token"])
	if at == "" {
		at = strOf(state.M["access_token"])
		rt = firstNonEmpty(rt, strOf(state.M["refresh_token"]))
	}
	if needsRefresh(state.M["expires_at"], CodexAccessTokenRefreshSkewSeconds, now) || lastRefreshStale(state.M["last_refresh"], CodexAccessTokenRefreshSkewSeconds, now) || opt.ForceRefresh {
		if rt == "" {
			return RuntimeCreds{}, NewAuthError("Codex auth is missing refresh_token.", "openai-codex", "codex_auth_missing_refresh_token", true)
		}
		ref, err := RefreshForm(ctx, FormRefreshOpts{
			TokenURL: firstNonEmpty(opt.TokenURL, CodexOAuthTokenURL),
			ClientID: CodexOAuthClientID, RefreshToken: rt, HTTP: opt.HTTP, Timeout: 20 * time.Second,
		})
		if err != nil {
			return RuntimeCreds{}, NewAuthError(err.Error(), "openai-codex", "codex_refresh_failed", false)
		}
		at, rt = ref.AccessToken, ref.RefreshToken
		if tokens == nil {
			tokens = pyval.NewMap()
			state.Set("tokens", tokens)
		}
		tokens.Set("access_token", at)
		tokens.Set("refresh_token", rt)
		state.Set("last_refresh", UTCNowZ(now))
		_ = store.SaveActiveProviderState("openai-codex", state)
	}
	if at == "" {
		return RuntimeCreds{}, NewAuthError("Codex access token missing.", "openai-codex", "codex_auth_missing", true)
	}
	return RuntimeCreds{Provider: "openai-codex", APIKey: at, BaseURL: "https://api.openai.com/v1", Source: "hermes-auth-store", APIMode: "codex_responses", LastRefresh: strOf(state.M["last_refresh"])}, nil
}

func resolveQwen(ctx context.Context, store *Store, state *pyval.Map, opt RuntimeOpts, now time.Time) (RuntimeCreds, error) {
	at := strOf(state.M["access_token"])
	rt := strOf(state.M["refresh_token"])
	base := firstNonEmpty(strOf(state.M["resource_url"]), DefaultQwenBaseURL)
	expMs := int64Field(state.M["expires_at_ms"])
	if opt.ForceRefresh || expiringMs(expMs, QwenAccessTokenRefreshSkewSeconds, now) {
		if rt == "" {
			return RuntimeCreds{}, NewAuthError("Qwen OAuth refresh token missing.", "qwen-oauth", "qwen_refresh_token_missing", true)
		}
		ref, err := RefreshForm(ctx, FormRefreshOpts{
			TokenURL: firstNonEmpty(opt.TokenURL, QwenOAuthTokenURL),
			ClientID: QwenOAuthClientID, RefreshToken: rt, HTTP: opt.HTTP, Timeout: 20 * time.Second,
		})
		if err != nil {
			return RuntimeCreds{}, NewAuthError(err.Error(), "qwen-oauth", "qwen_refresh_failed", false)
		}
		at, rt = ref.AccessToken, ref.RefreshToken
		state.Set("access_token", at)
		state.Set("refresh_token", rt)
		state.Set("expires_at_ms", now.UnixMilli()+int64(ref.ExpiresIn)*1000)
		_ = store.SaveActiveProviderState("qwen-oauth", state)
	}
	if at == "" {
		return RuntimeCreds{}, NewAuthError("Qwen OAuth credentials not found.", "qwen-oauth", "qwen_auth_missing", true)
	}
	return RuntimeCreds{Provider: "qwen-oauth", APIKey: at, BaseURL: strings.TrimRight(base, "/"), Source: "qwen-cli", APIMode: "chat_completions", ExpiresAtMs: int64Field(state.M["expires_at_ms"])}, nil
}

func resolveXai(ctx context.Context, store *Store, state *pyval.Map, opt RuntimeOpts, now time.Time) (RuntimeCreds, error) {
	tokens := mapAtTokens(state)
	at := strOf(tokens.M["access_token"])
	rt := strOf(tokens.M["refresh_token"])
	base := firstNonEmpty(strOf(state.M["base_url"]), DefaultXaiOAuthBaseURL)
	if at == "" && rt == "" {
		return RuntimeCreds{}, NewAuthError("No xAI OAuth credentials stored.", "xai-oauth", "xai_auth_missing", true)
	}
	if rt != "" && (opt.ForceRefresh || at == "") {
		tokenURL := firstNonEmpty(opt.TokenURL, XaioAuthIssuer+"/oauth2/token")
		ref, err := RefreshForm(ctx, FormRefreshOpts{
			TokenURL: tokenURL, ClientID: XaioAuthClientID, RefreshToken: rt, HTTP: opt.HTTP, Timeout: 20 * time.Second,
		})
		if err != nil {
			return RuntimeCreds{}, NewAuthError(err.Error(), "xai-oauth", "xai_refresh_failed", false)
		}
		at, rt = ref.AccessToken, ref.RefreshToken
		if tokens == nil {
			tokens = pyval.NewMap()
			state.Set("tokens", tokens)
		}
		tokens.Set("access_token", at)
		tokens.Set("refresh_token", rt)
		state.Set("last_refresh", UTCNowZ(now))
		_ = store.SaveActiveProviderState("xai-oauth", state)
	}
	if at == "" {
		return RuntimeCreds{}, NewAuthError("xAI OAuth access token missing.", "xai-oauth", "xai_auth_missing", true)
	}
	return RuntimeCreds{Provider: "xai-oauth", APIKey: at, BaseURL: strings.TrimRight(base, "/"), Source: "hermes-auth-store", APIMode: "codex_responses", LastRefresh: strOf(state.M["last_refresh"])}, nil
}

func resolveMinimax(ctx context.Context, store *Store, state *pyval.Map, opt RuntimeOpts, now time.Time) (RuntimeCreds, error) {
	at := strOf(state.M["access_token"])
	rt := strOf(state.M["refresh_token"])
	base := firstNonEmpty(strOf(state.M["inference_base_url"]), MinimaxOAuthGlobalInference)
	if opt.ForceRefresh || needsRefresh(state.M["expires_at"], MinimaxOAuthRefreshSkewSeconds, now) {
		if rt == "" {
			return RuntimeCreds{}, NewAuthError("MiniMax OAuth refresh token missing.", "minimax-oauth", "minimax_refresh_token_missing", true)
		}
		tokenURL := firstNonEmpty(opt.TokenURL, strings.TrimRight(strOf(state.M["token_url"]), "/"))
		if tokenURL == "" {
			return RuntimeCreds{}, NewAuthError("MiniMax OAuth token URL missing.", "minimax-oauth", "minimax_token_url_missing", true)
		}
		ref, err := RefreshForm(ctx, FormRefreshOpts{
			TokenURL: tokenURL, ClientID: MinimaxOAuthClientID, RefreshToken: rt, HTTP: opt.HTTP, Timeout: 20 * time.Second,
		})
		if err != nil {
			return RuntimeCreds{}, NewAuthError(err.Error(), "minimax-oauth", "minimax_refresh_failed", false)
		}
		at, rt = ref.AccessToken, ref.RefreshToken
		state.Set("access_token", at)
		state.Set("refresh_token", rt)
		state.Set("expires_at", UTCNowZ(now.Add(time.Duration(ref.ExpiresIn)*time.Second)))
		_ = store.SaveActiveProviderState("minimax-oauth", state)
	}
	if at == "" {
		return RuntimeCreds{}, NewAuthError("MiniMax OAuth access token missing.", "minimax-oauth", "minimax_auth_missing", true)
	}
	return RuntimeCreds{Provider: "minimax-oauth", APIKey: at, BaseURL: strings.TrimRight(base, "/"), Source: "oauth", APIMode: "anthropic_messages"}, nil
}

func mapAtTokens(state *pyval.Map) *pyval.Map {
	if state == nil {
		return nil
	}
	m, _ := state.M["tokens"].(*pyval.Map)
	return m
}

func needsRefresh(expiresAt any, skew int, now time.Time) bool {
	if expiresAt == nil || strOf(expiresAt) == "" {
		return false // managed / unknown expiry: use as-is
	}
	epoch, ok := ParseISOTimestamp(expiresAt)
	if !ok {
		return true
	}
	return epoch <= float64(now.Unix())+float64(skew)
}

func lastRefreshStale(last any, skew int, now time.Time) bool {
	epoch, ok := ParseISOTimestamp(last)
	if !ok {
		return true
	}
	return now.Unix() >= int64(epoch)+int64(3600-skew) // treat hour-old as needing check when forced paths use this
}

func expiringMs(expiresAtMs int64, skew int, now time.Time) bool {
	if expiresAtMs <= 0 {
		return true
	}
	return now.UnixMilli()+int64(skew)*1000 >= expiresAtMs
}

func int64Field(v any) int64 {
	switch x := v.(type) {
	case float64:
		return int64(x)
	case int64:
		return x
	case int:
		return int64(x)
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		if err != nil {
			return 0
		}
		return n
	default:
		return 0
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
