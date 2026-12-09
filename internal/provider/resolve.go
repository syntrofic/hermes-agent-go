package provider

import (
	"fmt"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Input is the explicit CLI/config request used to resolve a runtime.
type Input struct {
	Requested string // --provider (empty = config / HERMES_INFERENCE_PROVIDER / auto)
	Model     string // --model (empty = HERMES_INFERENCE_MODEL / config)
	BaseURL   string // --base-url
	APIKey    string // --api-key
}

// Runtime is the secret-safe-to-use (but still secret-bearing) resolved route.
// Callers must not log APIKey. Headers never include the raw key; Authorization
// is applied by the HTTP client.
type Runtime struct {
	Provider, Requested, APIMode, BaseURL, APIKey, Source, Model string
	Headers                                                      map[string]string
	Native                                                       string
	Code                                                         string
}

const (
	CodeMissingKey     = "missing_api_key"
	CodeMissingBaseURL = "missing_base_url"
	CodeMissingModel   = "missing_model"
	CodeUnknown        = "unknown_provider"
	CodeOAuth          = "oauth_unimplemented"
	CodeUnsupported    = "unsupported_api_mode"
)

// Official typography.
const (
	MsgNoModel = "hermes: no model configured (pass -m/--model or `hermes config set model <id>`)"
	MsgNoLLM   = "No LLM provider configured. Run `hermes model` to select a provider, or run `hermes setup` for first-time configuration."
)

type authError struct {
	msg, provider, code string
}

func (e authError) Error() string { return e.msg }

func errf(code, provider, format string, args ...any) error {
	return authError{msg: fmt.Sprintf(format, args...), provider: provider, code: code}
}

// ErrorCode returns the typography class of a Resolve error, or "".
func ErrorCode(err error) string {
	if e, ok := err.(authError); ok {
		return e.code
	}
	return ""
}

// Resolve is the P9a local subset of official resolve_runtime_provider:
// API-key chat_completions providers, OpenAI direct-alias, and custom/local
// endpoints. It never dials models.dev, OAuth, or a provider endpoint.
func Resolve(in Input) (Runtime, error) {
	modelCfg := loadModelConfig()
	model := firstNonEmpty(strings.TrimSpace(in.Model), secret("HERMES_INFERENCE_MODEL"), modelCfg.Default)
	if model == "" {
		return Runtime{}, errf(CodeMissingModel, "", "%s", MsgNoModel)
	}

	requested := resolveRequested(in.Requested, modelCfg.Provider)
	explicitKey := strings.TrimSpace(in.APIKey)
	explicitURL := strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")

	if spec, ok := Lookup(requested); ok && spec.AuthType == AuthOAuth {
		return resolveOAuthProvider(spec, requested, model, explicitKey, explicitURL)
	}

	// Official expand_direct_api_alias: typed "openai" → custom + OPENAI_BASE_URL or api.openai.com/v1.
	if requested == "openai" {
		base := firstNonEmpty(explicitURL, strings.TrimRight(secret("OPENAI_BASE_URL"), "/"), OpenAIAPIBaseURL)
		return finishCustomOrOpenAI("openai", model, base, explicitKey, "direct-alias")
	}

	if err := raiseIfLocalAliasMissingEndpoint(requested, explicitURL, modelCfg); err != nil {
		return Runtime{}, err
	}

	canon := Normalize(requested)
	if requested != "auto" && requested != "custom" && canon != "custom" {
		if spec, ok := Lookup(requested); ok && spec.AuthType == AuthAPIKey && spec.ID != "custom" {
			return resolveAPIKeyProvider(spec, requested, modelCfg, model, explicitKey, explicitURL)
		}
		if _, known := Lookup(requested); !known && requested != "" {
			// This port has no models.dev catalog: do not silently fall through to OpenRouter.
			return Runtime{}, errf(CodeUnknown, requested,
				"Unknown provider '%s'. Check 'hermes model' for available providers.", requested)
		}
	}

	return resolveFallback(requested, model, modelCfg, explicitKey, explicitURL)
}

type modelConfig struct {
	Default, Provider, BaseURL, APIKey, KeyEnv, APIMode string
}

func loadModelConfig() modelConfig {
	cfg, err := config.Load(home.ConfigPath())
	if err != nil || cfg == nil {
		return modelConfig{}
	}
	raw, ok := cfg.Get("model")
	if !ok || raw == nil {
		return modelConfig{}
	}
	if s := strings.TrimSpace(pyval.Str(raw)); s != "" && s != "None" && s != "null" {
		if _, isMap := raw.(*pyval.Map); !isMap {
			return modelConfig{Default: s}
		}
	}
	m, ok := raw.(*pyval.Map)
	if !ok {
		return modelConfig{}
	}
	out := modelConfig{
		Default:  strKey(m, "default"),
		Provider: strings.ToLower(strings.TrimSpace(strKey(m, "provider"))),
		BaseURL:  strings.TrimRight(strings.TrimSpace(strKey(m, "base_url")), "/"),
		APIKey:   firstNonEmpty(strKey(m, "api_key"), strKey(m, "api")),
		KeyEnv:   strKey(m, "key_env"),
		APIMode:  strKey(m, "api_mode"),
	}
	if out.Default == "" {
		out.Default = strKey(m, "model")
	}
	return out
}

func strKey(m *pyval.Map, key string) string {
	v, ok := m.Get(key)
	if !ok || v == nil {
		return ""
	}
	s := strings.TrimSpace(pyval.Str(v))
	if s == "None" || s == "null" {
		return ""
	}
	return s
}

func resolveRequested(explicit, cfgProvider string) string {
	if s := strings.ToLower(strings.TrimSpace(explicit)); s != "" {
		return s
	}
	if s := strings.ToLower(strings.TrimSpace(cfgProvider)); s != "" {
		return s
	}
	if s := strings.ToLower(strings.TrimSpace(secret("HERMES_INFERENCE_PROVIDER"))); s != "" {
		return s
	}
	return "auto"
}

func resolveAPIKeyProvider(spec Spec, requested string, cfg modelConfig, model, explicitKey, explicitURL string) (Runtime, error) {
	base := explicitURL
	if base == "" && sameProvider(spec.ID, cfg.Provider) {
		base = cfg.BaseURL
	}
	if base == "" && spec.BaseURLEnv != "" {
		base = strings.TrimRight(secret(spec.BaseURLEnv), "/")
	}
	if base == "" {
		base = strings.TrimRight(spec.BaseURL, "/")
	}
	key := firstUsable(explicitKey)
	if key == "" {
		for _, env := range spec.EnvVars {
			if v := firstUsable(secret(env)); v != "" {
				key = v
				break
			}
		}
	}
	if !HasUsableSecret(key) {
		hint := ""
		if len(spec.EnvVars) > 0 {
			hint = " Set " + strings.Join(spec.EnvVars, ", ") + "."
		}
		return Runtime{}, errf(CodeMissingKey, spec.ID, "No usable credentials found for provider '%s'.%s", spec.ID, hint)
	}
	return decorate(Runtime{
		Provider:  spec.ID,
		Requested: requested,
		APIMode:   spec.APIMode,
		BaseURL:   base,
		APIKey:    key,
		Source:    "env",
		Model:     model,
		Native:    spec.Native,
		Headers:   copyHeaders(spec.Headers),
	})
}

func sameProvider(specID, configured string) bool {
	if configured == "" {
		return false
	}
	return Normalize(configured) == specID || strings.EqualFold(configured, specID)
}

func raiseIfLocalAliasMissingEndpoint(requested, explicitURL string, cfg modelConfig) error {
	if requested == "" || requested == "custom" || requested == "auto" {
		return nil
	}
	if Normalize(requested) != "custom" {
		return nil
	}
	if strings.TrimSpace(explicitURL) != "" || secret("CUSTOM_BASE_URL") != "" {
		return nil
	}
	if cfg.BaseURL != "" && trustworthyCustomBase(cfg.BaseURL, cfg.Provider) {
		return nil
	}
	return errf(CodeMissingBaseURL, requested,
		"provider '%s' has no endpoint configured, so the request is not sent anywhere "+
			"(it would otherwise fall back to OpenRouter). Set providers.%s.base_url or "+
			"model.base_url in config.yaml.", requested, requested)
}

func trustworthyCustomBase(baseURL, cfgProvider string) bool {
	if strings.TrimSpace(baseURL) == "" {
		return false
	}
	// Official: a trusted model.base_url for bare custom / auto. Cloud roots are not this path.
	if HostMatches(baseURL, "openrouter.ai") || HostMatches(baseURL, "anthropic.com") || HostMatches(baseURL, "openai.com") {
		return false
	}
	p := strings.ToLower(strings.TrimSpace(cfgProvider))
	return p == "" || p == "auto" || Normalize(p) == "custom"
}

func resolveFallback(requested, model string, cfg modelConfig, explicitKey, explicitURL string) (Runtime, error) {
	requestedNorm := requested
	if requestedNorm != "" && requestedNorm != "custom" && Normalize(requestedNorm) == "custom" {
		requestedNorm = "custom"
	}
	envORBase := strings.TrimRight(secret("OPENROUTER_BASE_URL"), "/")
	envCustom := strings.TrimRight(secret("CUSTOM_BASE_URL"), "/")
	useConfigBase := cfg.BaseURL != "" && explicitURL == "" && ((requestedNorm == "auto" && (cfg.Provider == "" || cfg.Provider == "auto")) ||
		(requestedNorm == "custom" && trustworthyCustomBase(cfg.BaseURL, cfg.Provider)) ||
		(requestedNorm == "openrouter" && cfg.Provider == "openrouter"))
	base := firstNonEmpty(explicitURL, envCustom, pick(useConfigBase, cfg.BaseURL, ""), envORBase, OpenRouterBaseURL)
	base = strings.TrimRight(base, "/")

	isORURL := HostMatches(base, "openrouter.ai")
	isORContext := isORURL || (requestedNorm == "openrouter" && ((useConfigBase && cfg.Provider == "openrouter" && base == cfg.BaseURL) ||
		(envORBase != "" && base == envORBase)))

	var key string
	if isORContext {
		openaiKey := secret("OPENAI_API_KEY")
		openaiBase := strings.TrimRight(secret("OPENAI_BASE_URL"), "/")
		openaiOK := false
		if Hostname(openaiBase) != "" {
			openaiOK = SameOrigin(openaiBase, base)
		} else {
			openaiOK = !isORURL || LooksLikeOpenRouterKey(openaiKey)
		}
		orKey := secret("OPENROUTER_API_KEY")
		legacy := ""
		if openaiOK {
			legacy = openaiKey
		}
		key = firstUsable(explicitKey, orKey, legacy)
	} else {
		cfgKey := ""
		if useConfigBase && base == cfg.BaseURL {
			cfgKey = cfg.APIKey
			if cfgKey == "" && cfg.KeyEnv != "" {
				cfgKey = secret(cfg.KeyEnv)
			}
		}
		gated := hostGatedKeys(base)
		key = firstUsable(append([]string{explicitKey, cfgKey}, gated...)...)
	}

	if requestedNorm == "custom" {
		if key == "" && !isORURL {
			key = NoKeyPlaceholder
		}
		if key == "" && isORURL {
			return Runtime{}, errf(CodeMissingKey, "custom",
				"provider 'custom' resolved without credentials (no endpoint or API key configured). "+
					"If this is a named custom provider, use its real name (see providers: in config.yaml).")
		}
		return finishCustomOrOpenAI(requested, model, base, key, sourceOf(explicitKey, explicitURL))
	}

	// auto / openrouter fallback
	if !HasUsableSecret(key) {
		return Runtime{}, errf(CodeMissingKey, "openrouter", "%s", MsgNoLLM)
	}
	return decorate(Runtime{
		Provider:  "openrouter",
		Requested: requested,
		APIMode:   APIModeChat,
		BaseURL:   base,
		APIKey:    key,
		Source:    sourceOf(explicitKey, explicitURL),
		Model:     model,
		Headers:   copyHeaders(openRouterHeaders),
	})
}

func finishCustomOrOpenAI(requested, model, base, key, source string) (Runtime, error) {
	mode := APIModeChat
	if isOfficialOpenAIHost(base) {
		mode = APIModeResponses
	}
	if key == "" && !HostMatches(base, "openrouter.ai") {
		// Host-gated env keys, then no-key-required for a local/custom server.
		key = firstUsable(hostGatedKeys(base)...)
		if key == "" {
			if mode == APIModeResponses {
				return Runtime{}, errf(CodeMissingKey, "openai",
					"No usable credentials found for provider 'openai'. Set OPENAI_API_KEY.")
			}
			key = NoKeyPlaceholder
		}
	}
	if mode == APIModeResponses && (key == NoKeyPlaceholder || !HasUsableSecret(key)) {
		return Runtime{}, errf(CodeMissingKey, "openai",
			"No usable credentials found for provider 'openai'. Set OPENAI_API_KEY.")
	}
	return decorate(Runtime{
		Provider:  "custom",
		Requested: requested,
		APIMode:   mode,
		BaseURL:   strings.TrimRight(base, "/"),
		APIKey:    key,
		Source:    source,
		Model:     model,
	})
}

func isOfficialOpenAIHost(baseURL string) bool {
	return HostMatches(baseURL, "api.openai.com")
}

func hostGatedKeys(baseURL string) []string {
	openaiBase := strings.TrimRight(secret("OPENAI_BASE_URL"), "/")
	openaiOK := openaiEnvKeyAuthoritative(baseURL, openaiBase)
	orOK := HostMatches(baseURL, "openrouter.ai")
	return []string{
		pick(openaiOK, secret("OPENAI_API_KEY"), ""),
		pick(orOK, secret("OPENROUTER_API_KEY"), ""),
		hostDerivedKey(baseURL),
	}
}

func openaiEnvKeyAuthoritative(baseURL, envOpenAIBase string) bool {
	if HostMatches(baseURL, "openai.com") || HostMatches(baseURL, "openai.azure.com") {
		return true
	}
	envOpenAIBase = strings.TrimRight(strings.TrimSpace(envOpenAIBase), "/")
	return envOpenAIBase != "" && strings.TrimRight(strings.TrimSpace(baseURL), "/") == envOpenAIBase
}

func hostDerivedKey(baseURL string) string {
	// Official _host_derived_api_key: vendor label from the hostname, skipping
	// OPENAI/OPENROUTER/OLLAMA (those have their own host-gated paths).
	host := Hostname(baseURL)
	if host == "" || host == "localhost" || strings.Contains(host, ":") {
		return ""
	}
	labels := strings.Split(host, ".")
	if last := labels[len(labels)-1]; containsDigit(last) {
		return "" // IP-like TLD
	}
	for len(labels) > 0 && (labels[0] == "api" || labels[0] == "www") {
		labels = labels[1:]
	}
	if len(labels) < 2 {
		return ""
	}
	raw := labels[len(labels)-2]
	var b strings.Builder
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	sanitized := strings.ToUpper(b.String())
	if sanitized == "" || sanitized[0] < 'A' || sanitized[0] > 'Z' ||
		sanitized == "OPENAI" || sanitized == "OPENROUTER" || sanitized == "OLLAMA" {
		return ""
	}
	return secret(sanitized + "_API_KEY")
}

func decorate(rt Runtime) (Runtime, error) {
	if rt.APIMode != "" && rt.APIMode != APIModeChat && rt.APIMode != APIModeAnthropic && rt.APIMode != APIModeResponses && rt.APIMode != APIModeBedrock {
		rt.Code = CodeUnsupported
		return rt, errf(CodeUnsupported, rt.Provider,
			"%s: not implemented yet in hermes-agent-go (see PARITY.md)", rt.APIMode)
	}
	return rt, nil
}

func sourceOf(explicitKey, explicitURL string) string {
	if strings.TrimSpace(explicitKey) != "" || strings.TrimSpace(explicitURL) != "" {
		return "explicit"
	}
	return "env/config"
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func pick(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}

func copyHeaders(h map[string]string) map[string]string {
	if len(h) == 0 {
		return nil
	}
	out := make(map[string]string, len(h))
	for k, v := range h {
		out[k] = v
	}
	return out
}

func containsDigit(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			return true
		}
	}
	return false
}

// resolveOAuthProvider loads auth.json / provider OAuth state via internal/oauth
// and returns a usable Runtime. Missing credentials keep CodeOAuth typography.
func resolveOAuthProvider(spec Spec, requested, model, explicitKey, explicitURL string) (Runtime, error) {
	if explicitKey != "" {
		base := firstNonEmpty(explicitURL, oauthDefaultBase(spec.ID))
		mode := spec.APIMode
		return decorate(Runtime{
			Provider: spec.ID, Requested: requested, APIMode: mode,
			BaseURL: base, APIKey: explicitKey, Source: "explicit", Model: model,
		})
	}
	creds, err := oauth.ResolveRuntimeCredentials(spec.ID, oauth.RuntimeOpts{})
	if err != nil {
		if ae, ok := err.(*oauth.AuthError); ok {
			code := CodeOAuth
			if ae.Code == "oauth_unimplemented" {
				code = CodeOAuth
			}
			return Runtime{}, errf(code, spec.ID, "%s", ae.Message)
		}
		return Runtime{}, errf(CodeOAuth, spec.ID, "%s", err.Error())
	}
	base := firstNonEmpty(explicitURL, creds.BaseURL, oauthDefaultBase(spec.ID))
	mode := firstNonEmpty(creds.APIMode, spec.APIMode)
	return decorate(Runtime{
		Provider: spec.ID, Requested: requested, APIMode: mode,
		BaseURL: base, APIKey: creds.APIKey, Source: creds.Source, Model: model,
	})
}

func oauthDefaultBase(id string) string {
	switch id {
	case "nous":
		return oauth.DefaultNousInferenceURL
	case "openai-codex":
		return OpenAIAPIBaseURL
	case "qwen-oauth":
		return oauth.DefaultQwenBaseURL
	case "xai-oauth":
		return oauth.DefaultXaiOAuthBaseURL
	case "minimax-oauth":
		return oauth.MinimaxOAuthGlobalInference
	default:
		return ""
	}
}
