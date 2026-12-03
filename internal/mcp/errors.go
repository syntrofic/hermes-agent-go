package mcp

import (
	"regexp"
	"strings"
)

// Official credential-like patterns (tools/mcp/common.py _CREDENTIAL_PATTERN), replaced with [REDACTED]
// before typography reaches the model or tests. Fixtures must stay obviously fake.
var credentialPattern = regexp.MustCompile(
	`(?i)(?:ghp_[A-Za-z0-9_]{1,255}|sk-[A-Za-z0-9_-](?:\.?[A-Za-z0-9_-]){0,254}|Bearer\s+\S+|(?:token|key|API_KEY|password|secret)=[^\s&,;"']{1,255})`)

// SanitizeError is official _sanitize_error: mask credential-shaped text. It does not invent tokens.
func SanitizeError(text string) string {
	return credentialPattern.ReplaceAllString(text, "[REDACTED]")
}

func sanitizeShown(text string) string {
	return SanitizeError(RedactURLCredentials(text))
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}
