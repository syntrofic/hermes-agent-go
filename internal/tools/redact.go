package tools

import (
	"path/filepath"
	"regexp"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/redact"
)

// prefixTokenRe / jwtRe: the credential-shape probe urlsafety uses on URL components.

var (
	prefixTokenRe = regexp.MustCompile(
		`(?:sk-[A-Za-z0-9_-](?:\.?[A-Za-z0-9_-]){9,}` +
			`|ctx7sk-[A-Za-z0-9_-]{10,}` +
			`|ghp_[A-Za-z0-9]{10,}` +
			`|github_pat_[A-Za-z0-9_]{10,}` +
			`|gh[ousr]_[A-Za-z0-9]{10,}` +
			`|xox[baprs]-[A-Za-z0-9-]{10,}` +
			`|xapp-\d+-[A-Za-z0-9-]{10,}` +
			`|AKIA[A-Z0-9]{16}` +
			`|AIza[A-Za-z0-9_-]{30,}` +
			`|sk_live_[A-Za-z0-9]{10,}` +
			`|sk_test_[A-Za-z0-9]{10,}` +
			`|xai-[A-Za-z0-9_-]{10,}` +
			`)`)
	jwtRe = regexp.MustCompile(`eyJ[A-Za-z0-9_-]{10,}(?:\.[A-Za-z0-9_=-]{4,}){0,2}`)
)

// redactSensitiveText is official redact_sensitive_text(text, file_read=True,
// secret_file=...) as read_file / search_files call it.
func redactSensitiveText(text string, secretFile bool) string {
	return redact.SensitiveText(text, redact.Options{FileRead: true, SecretFile: secretFile})
}

// RedactSensitiveTextForce is official redact_sensitive_text(text, force=True).
func RedactSensitiveTextForce(text string) string { return redact.Force(text) }

func isSecretFileArg(path string) bool {
	base := strings.ToLower(filepath.Base(path))
	if projectEnvBasename(base) {
		return true
	}
	for _, n := range []string{".netrc", "_netrc", ".pgpass", ".npmrc", ".pypirc", ".git-credentials"} {
		if base == n {
			return true
		}
	}
	parts := strings.Split(filepath.ToSlash(strings.ToLower(path)), "/")
	if len(parts) >= 2 && parts[len(parts)-1] == "credentials" && parts[len(parts)-2] == ".aws" {
		return true
	}
	if base == "config.yaml" || strings.HasPrefix(base, "config.yaml.good.") || strings.HasPrefix(base, "config.yaml.corrupt.") {
		for _, p := range parts {
			if p == ".hermes" {
				return true
			}
		}
	}
	for _, n := range shellRCFiles {
		if base == n {
			return true
		}
	}
	return false
}

// RedactSensitiveTextFileRead is official redact_sensitive_text(..., file_read=True)
// typography (non-reusable prefix sentinels). Used to contrast preview force=True.
func RedactSensitiveTextFileRead(text string) string {
	return redactSensitiveText(text, false)
}
