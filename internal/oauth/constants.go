package oauth

// Official auth endpoint constants (hermes_cli/auth_constants.py + anthropic_credentials.py).
// Token endpoints are never dialed from tests without httpxtest / injected URLs.
const (
	AnthropicOAuthClientID    = "9d1c250a-e61b-44d9-88ed-5944d1962f5e"
	AnthropicOAuthTokenUA     = "axios/1.7.9"
	AnthropicOAuthRedirectURI = "https://console.anthropic.com/oauth/code/callback"
	AnthropicOAuthScopes      = "org:create_api_key user:profile user:inference"

	CodexOAuthClientID                 = "app_EMoamEEZ73f0CkXaXp7hrann"
	CodexOAuthTokenURL                 = "https://auth.openai.com/oauth/token"
	CodexAccessTokenRefreshSkewSeconds = 120

	QwenOAuthClientID                 = "f0304373b74a44d2b584a3fb70ca9e56"
	QwenOAuthTokenURL                 = "https://chat.qwen.ai/api/v1/oauth2/token"
	QwenAccessTokenRefreshSkewSeconds = 120
	DefaultQwenBaseURL                = "https://portal.qwen.ai/v1"

	XaioAuthClientID       = "b1a00492-073a-47ea-816f-4c329264a828"
	XaioAuthScope          = "openid profile email offline_access grok-cli:access api:access"
	XaioAuthIssuer         = "https://auth.x.ai"
	XaioAuthDeviceCodeURL  = XaioAuthIssuer + "/oauth2/device/code"
	DefaultXaiOAuthBaseURL = "https://api.x.ai/v1"

	MinimaxOAuthClientID           = "78257093-7e40-4613-99e0-527b14b39113"
	MinimaxOAuthScope              = "group_id profile model.completion"
	MinimaxOAuthGrantType          = "urn:ietf:params:oauth:grant-type:user_code"
	MinimaxOAuthGlobalPortal       = "https://api.minimax.io"
	MinimaxOAuthCNPortal           = "https://api.minimaxi.com"
	MinimaxOAuthGlobalInference    = "https://api.minimax.io/anthropic"
	MinimaxOAuthCNInference        = "https://api.minimaxi.com/anthropic"
	MinimaxOAuthRefreshSkewSeconds = 60

	CodexOAuthIssuer    = "https://auth.openai.com"
	DefaultCodexBaseURL = "https://chatgpt.com/backend-api/codex"

	DefaultNousInferenceURL = "https://inference-api.nousresearch.com/v1"
	DefaultNousClientID     = "hermes-cli"
)

// AnthropicOAuthTokenURLs is official _OAUTH_TOKEN_URLS (live first, console fallback).
var AnthropicOAuthTokenURLs = []string{
	"https://platform.claude.com/v1/oauth/token",
	"https://console.anthropic.com/v1/oauth/token",
}

// QwenOAuthDiscontinued is official QWEN_OAUTH_DISCONTINUED (interactive login message).
const QwenOAuthDiscontinued = "Qwen OAuth was discontinued on 2026-04-15 and current Qwen CLI no longer creates " +
	"~/.qwen/oauth_creds.json. Pick an API-key provider in `hermes model` instead: " +
	"Alibaba Cloud (Token Plan), Alibaba Cloud (Coding Plan) or Qwen Cloud."

// OpenRouter PKCE (https://openrouter.ai/docs/guides/overview/auth/oauth).
const (
	OpenRouterAuthURL      = "https://openrouter.ai/auth"
	OpenRouterAuthKeysURL  = "https://openrouter.ai/api/v1/auth/keys"
	OpenRouterOAuthDocsURL = "https://openrouter.ai/docs/guides/overview/auth/oauth"
)
