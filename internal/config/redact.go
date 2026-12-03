package config

import (
	"math/big"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

var envConfigKeys = map[string]bool{}

func init() {
	for _, k := range strings.Fields(`OPENROUTER_API_KEY OPENAI_API_KEY ANTHROPIC_API_KEY VOICE_TOOLS_OPENAI_KEY
EXA_API_KEY PARALLEL_API_KEY FIRECRAWL_API_KEY FIRECRAWL_API_URL FIRECRAWL_GATEWAY_URL TOOL_GATEWAY_URL CONNECTOR_GATEWAY_URL
TOOL_GATEWAY_DOMAIN TOOL_GATEWAY_SCHEME TOOL_GATEWAY_USER_TOKEN TAVILY_API_KEY PERPLEXITY_API_KEY API_SERVER_KEY
BROWSERBASE_API_KEY BROWSERBASE_PROJECT_ID BROWSER_USE_API_KEY FAL_KEY TELEGRAM_BOT_TOKEN DISCORD_BOT_TOKEN
TERMINAL_SSH_HOST TERMINAL_SSH_USER TERMINAL_SSH_KEY SUDO_PASSWORD SLACK_BOT_TOKEN SLACK_APP_TOKEN GITHUB_TOKEN`) {
		envConfigKeys[k] = true
	}
}

var (
	secretKeys = map[string]bool{"api_key": true, "apikey": true, "key": true, "token": true, "access_token": true, "refresh_token": true,
		"id_token": true, "secret": true, "client_secret": true, "password": true, "passwd": true, "authorization": true,
		"private_key": true, "bearer": true, "jwt": true}
	secretSuffixes    = []string{"_api_key", "_token", "_secret", "_password", "_key", "_access_key"}
	nonSecretSuffixes = []string{"_url", "_host", "_user", "_id", "_domain", "_scheme"}
	envPlaceholderRe  = regexp.MustCompile(`^\$\{[A-Za-z_][A-Za-z0-9_]*\}$`)
	displayControlRe  = regexp.MustCompile("[\\x00-\\x1f\\x7f\\x{80}-\\x{9f}\\x{200b}-\\x{200f}\\x{202a}-\\x{202e}\\x{2060}-\\x{2064}]")
)

// IsEnvConfigKey is hermes_cli.config._is_env_config_key.
func IsEnvConfigKey(key string) bool {
	if strings.Contains(key, ".") {
		return false
	}
	u := strings.ToUpper(key)
	return envConfigKeys[u] || strings.HasSuffix(u, "_API_KEY") || strings.HasSuffix(u, "_TOKEN") ||
		strings.HasSuffix(u, "_SECRET") || strings.HasPrefix(u, "TERMINAL_SSH")
}

func hasAnySuffix(s string, sufs []string) bool {
	for _, x := range sufs {
		if strings.HasSuffix(s, x) {
			return true
		}
	}
	return false
}

// IsSecretConfigKey is _is_secret_config_key.
func IsSecretConfigKey(key string) bool {
	leaf := key
	if i := strings.LastIndex(key, "."); i >= 0 {
		leaf = key[i+1:]
	}
	leaf = strings.ReplaceAll(strings.ToLower(leaf), "-", "_")
	if IsEnvConfigKey(key) {
		return !hasAnySuffix(leaf, nonSecretSuffixes)
	}
	return secretKeys[leaf] || hasAnySuffix(leaf, secretSuffixes)
}

// MaskSecret is agent.redact.mask_secret with default arguments.
func MaskSecret(v string) string {
	v = displayControlRe.ReplaceAllString(v, "")
	if v == "" {
		return ""
	}
	if utf8.RuneCountInString(v) < 12 {
		return "***"
	}
	r := []rune(v)
	return string(r[:4]) + "..." + string(r[len(r)-4:])
}

func maskableText(v any) string {
	switch x := v.(type) {
	case bool:
		return ""
	case int64, *big.Int, float64:
		return pyval.Str(x)
	case string:
		return x
	}
	return ""
}

// RedactValue is redact_config_value (structural masking of secret-shaped keys).
func RedactValue(v any, depth int) any {
	if depth > 20 {
		return v
	}
	switch x := v.(type) {
	case *pyval.Map:
		m := pyval.NewMap()
		for _, k := range x.Keys {
			val := x.M[k]
			if t := maskableText(val); IsSecretConfigKey(k) && t != "" && !envPlaceholderRe.MatchString(t) {
				m.Set(k, MaskSecret(t))
			} else {
				m.Set(k, RedactValue(val, depth+1))
			}
		}
		return m
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = RedactValue(e, depth+1)
		}
		return out
	}
	return v
}

// RedactEnabled mirrors agent.redact._REDACT_ENABLED (+ the security.redact_secrets bridge).
func RedactEnabled(cfg *pyval.Map) bool {
	if v, ok := os.LookupEnv("HERMES_REDACT_SECRETS"); ok {
		switch strings.ToLower(v) {
		case "1", "true", "yes", "on":
			return true
		}
		return false
	}
	if sec, ok := cfg.M["security"].(*pyval.Map); ok {
		if b, ok := sec.M["redact_secrets"].(bool); ok {
			return b
		}
	}
	return true
}

// MaskForGet applies the `config get` display masking.
func MaskForGet(key string, v any, cfg *pyval.Map) any {
	if !RedactEnabled(cfg) {
		return v
	}
	if t := maskableText(v); t != "" {
		if IsSecretConfigKey(key) && !envPlaceholderRe.MatchString(t) {
			return MaskSecret(t)
		}
		return v
	}
	return RedactValue(v, 0)
}
