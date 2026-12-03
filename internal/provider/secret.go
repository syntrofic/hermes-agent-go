package provider

import (
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
)

var placeholderSecrets = map[string]bool{
	"*": true, "**": true, "***": true, "changeme": true,
	"your_api_key": true, "your_api_key_here": true, "your-api-key": true,
	"placeholder": true, "example": true, "dummy": true, "null": true, "none": true,
}

// HasUsableSecret is official has_usable_secret (min length 4, placeholders excluded).
func HasUsableSecret(value string) bool {
	cleaned := strings.TrimSpace(value)
	if len(cleaned) < 4 {
		return false
	}
	if placeholderSecrets[strings.ToLower(cleaned)] {
		return false
	}
	return !isPlaceholderShape(cleaned)
}

func isPlaceholderShape(value string) bool {
	lowered := strings.ToLower(value)
	if strings.HasPrefix(lowered, "your_") && strings.HasSuffix(lowered, "_here") {
		return true
	}
	for _, prefix := range []string{"sk-", "ghp_", "hf_"} {
		if strings.HasPrefix(lowered, prefix) {
			tail := lowered[len(prefix):]
			if tail != "" && allChar(tail, 'x') {
				return true
			}
		}
	}
	stripped := strings.NewReplacer(" ", "", "-", "", "_", "").Replace(lowered)
	return stripped != "" && allChar(stripped, 'x')
}

func allChar(s string, c byte) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != c {
			return false
		}
	}
	return true
}

// LooksLikeOpenRouterKey is official looks_like_openrouter_key.
func LooksLikeOpenRouterKey(value string) bool {
	return strings.HasPrefix(strings.TrimSpace(value), "sk-or-")
}

func secret(key string) string {
	v, ok := config.GetEnvValuePreferDotenv(key)
	if !ok {
		return ""
	}
	return strings.TrimSpace(v)
}

func firstUsable(vals ...string) string {
	for _, v := range vals {
		if HasUsableSecret(v) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
