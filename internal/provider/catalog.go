package provider

import "strings"

// Spec is a bundled, file-local provider definition. It is compiled from the
// official v0.23.6 plugin/overlay registrations and does not fetch models.dev.
type Spec struct {
	ID, DisplayName, APIMode, AuthType, BaseURL, BaseURLEnv string
	EnvVars, Aliases                                        []string
	Native                                                  string // "gemini" when official uses a native client
	Headers                                                 map[string]string
}

const (
	APIModeChat       = "chat_completions"
	APIModeAnthropic  = "anthropic_messages"
	APIModeResponses  = "codex_responses"
	APIModeBedrock    = "bedrock_converse"
	AuthAPIKey        = "api_key"
	AuthOAuth         = "oauth"
	OpenRouterBaseURL = "https://openrouter.ai/api/v1"
	OpenAIAPIBaseURL  = "https://api.openai.com/v1"
	NoKeyPlaceholder  = "no-key-required"
)

var openRouterHeaders = map[string]string{
	"HTTP-Referer": "https://hermes-agent.nousresearch.com",
	"X-Title":      "Hermes Agent",
}

// Bundled chat_completions-relevant and classification-only specs for P9a.
var bundled = []Spec{
	{
		ID: "openrouter", DisplayName: "OpenRouter", APIMode: APIModeChat, AuthType: AuthAPIKey,
		EnvVars: []string{"OPENROUTER_API_KEY"}, BaseURL: OpenRouterBaseURL, BaseURLEnv: "OPENROUTER_BASE_URL",
		Aliases: []string{"or"}, Headers: openRouterHeaders,
	},
	{
		ID: "deepseek", DisplayName: "DeepSeek", APIMode: APIModeChat, AuthType: AuthAPIKey,
		EnvVars: []string{"DEEPSEEK_API_KEY"}, BaseURL: "https://api.deepseek.com/v1", BaseURLEnv: "DEEPSEEK_BASE_URL",
		Aliases: []string{"deep-seek"},
	},
	{
		ID: "gemini", DisplayName: "Google AI Studio", APIMode: APIModeChat, AuthType: AuthAPIKey,
		EnvVars: []string{"GOOGLE_API_KEY", "GEMINI_API_KEY"},
		BaseURL: "https://generativelanguage.googleapis.com/v1beta", BaseURLEnv: "GEMINI_BASE_URL",
		Aliases: []string{"google", "google-gemini", "google-ai-studio"},
		Native:  "gemini",
	},
	{
		ID: "anthropic", DisplayName: "Anthropic", APIMode: APIModeAnthropic, AuthType: AuthAPIKey,
		EnvVars: []string{"ANTHROPIC_API_KEY"}, BaseURL: "https://api.anthropic.com",
		Aliases: []string{"claude", "claude-code"},
	},
	{
		ID: "custom", DisplayName: "Custom endpoint", APIMode: APIModeChat, AuthType: AuthAPIKey,
		EnvVars: nil, BaseURL: "",
		Aliases: []string{"ollama", "local", "vllm", "llamacpp", "llama.cpp", "llama-cpp"},
	},
	// OAuth / device-code providers: classified so Resolve can refuse without pretending a login.
	{ID: "nous", DisplayName: "Nous Portal", APIMode: APIModeChat, AuthType: AuthOAuth, Aliases: nil},
	{ID: "openai-codex", DisplayName: "ChatGPT or Codex Subscription", APIMode: APIModeResponses, AuthType: AuthOAuth,
		Aliases: []string{"codex", "chatgpt", "chatgpt-codex"}},
	{ID: "qwen-oauth", DisplayName: "Qwen OAuth", APIMode: APIModeChat, AuthType: AuthOAuth},
	{ID: "xai-oauth", DisplayName: "xAI Grok OAuth", APIMode: APIModeResponses, AuthType: AuthOAuth,
		Aliases: []string{"grok-oauth", "x-ai-oauth"}},
	{ID: "minimax-oauth", DisplayName: "MiniMax OAuth", APIMode: APIModeAnthropic, AuthType: AuthOAuth},
	{ID: "bedrock", DisplayName: "AWS Bedrock", APIMode: APIModeBedrock, AuthType: AuthAPIKey,
		BaseURLEnv: "AWS_BEARER_TOKEN_BEDROCK"},
	{ID: "vertex", DisplayName: "Google Vertex AI", APIMode: APIModeChat, AuthType: AuthOAuth,
		Aliases: []string{"google-vertex", "vertex-ai", "gcp-vertex", "vertexai"}},
}

var (
	byID    = map[string]Spec{}
	aliases = map[string]string{}
)

func init() {
	for _, s := range bundled {
		byID[s.ID] = s
		for _, a := range s.Aliases {
			aliases[a] = s.ID
		}
	}
}

// Normalize is official normalize_provider for the bundled subset (lowercase + aliases).
// The typed name "openai" is NOT aliased to OpenRouter here: official runtime
// expand_direct_api_alias maps it to a custom OpenAI-compatible endpoint.
func Normalize(name string) string {
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" {
		return ""
	}
	if canon, ok := aliases[key]; ok {
		return canon
	}
	if _, ok := byID[key]; ok {
		return key
	}
	return key
}

func Lookup(name string) (Spec, bool) {
	s, ok := byID[Normalize(name)]
	return s, ok
}
