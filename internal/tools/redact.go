package tools

import (
	"path/filepath"
	"regexp"
	"strings"
)

// Official file-read sentinels. file_read uses non-reusable masks for prefix tokens
// so a later write cannot persist a truncated-looking key.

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
	authBearerRe  = regexp.MustCompile(`(?i)(Authorization:\s*Bearer\s+)\S+`)
	urlUserinfoRe = regexp.MustCompile(`(://[^/\s:@]+):([^@/\s]+)@`)
	pemRe         = regexp.MustCompile(`-----BEGIN [^-]*PRIVATE KEY-----[\s\S]*?-----END [^-]*PRIVATE KEY-----`)
	jwtRe         = regexp.MustCompile(`eyJ[A-Za-z0-9_-]{10,}(?:\.[A-Za-z0-9_=-]{4,}){0,2}`)
	assignRe      = regexp.MustCompile(`(?m)^([A-Za-z_][A-Za-z0-9_]*)=(.*)$`)
)

// Prefix labels longest-first so sk_live_ wins over sk_ when applicable.
var prefixLabels = []string{
	"github_pat_", "ctx7sk-", "sk_live_", "sk_test_", "bb_live_",
	"ghp_", "gho_", "ghu_", "ghs_", "ghr_", "xapp-", "xox",
	"sk-", "AKIA", "AIza", "GOCSPX-", "ya29", "pplx-", "fal_", "fc-",
	"gAAAA", "SG", "hf_", "xai-", "glpat-", "pk-lf-",
}

var secretAssignKeys = map[string]bool{
	"PASSWORD": true, "PASSWD": true, "SECRET": true, "TOKEN": true,
	"API_KEY": true, "ACCESS_KEY": true, "PRIVATE_KEY": true, "AUTH": true,
	"CREDENTIALS": true, "OPENAI_API_KEY": true, "AWS_SECRET_ACCESS_KEY": true,
}

func redactSensitiveText(text string, secretFile bool) string {
	// Official file-read typography (non-reusable prefix sentinels, URL userinfo).
	// P5b goldens pin this path; do not change it for preview force=True masks.
	return redactSensitiveTextMode(text, true, secretFile)
}

// RedactSensitiveTextForce is official redact_sensitive_text(..., force=True)
// without file_read: prefix tokens use the head/tail mask, not the non-reusable
// sentinel, and URL userinfo is left to the optional credentials flag (off here).
func RedactSensitiveTextForce(text string) string {
	return redactSensitiveTextMode(text, false, false)
}

func redactSensitiveTextMode(text string, fileRead, secretFile bool) string {
	if text == "" {
		return text
	}
	text = pemRe.ReplaceAllString(text, "[REDACTED PRIVATE KEY]")
	text = authBearerRe.ReplaceAllString(text, "${1}***")
	if fileRead {
		text = prefixTokenRe.ReplaceAllStringFunc(text, maskNonreusable)
		text = urlUserinfoRe.ReplaceAllString(text, "${1}:***@")
	} else {
		text = prefixTokenRe.ReplaceAllStringFunc(text, maskTokenHeadTail)
	}
	text = jwtRe.ReplaceAllStringFunc(text, maskTokenHeadTail)
	if secretFile {
		text = redactSecretAssignments(text)
	}
	return text
}

func maskNonreusable(token string) string {
	for _, p := range prefixLabels {
		if strings.HasPrefix(token, p) {
			return "«redacted:" + p + "…»"
		}
	}
	return "«redacted-secret»"
}

func maskTokenHeadTail(token string) string {
	if token == "" {
		return "***"
	}
	if len(token) < 18 {
		return "***"
	}
	return token[:6] + "..." + token[len(token)-4:]
}

func redactSecretAssignments(text string) string {
	return assignRe.ReplaceAllStringFunc(text, func(line string) string {
		m := assignRe.FindStringSubmatch(line)
		if m == nil {
			return line
		}
		key, val := m[1], m[2]
		ukey := strings.ToUpper(key)
		secret := secretAssignKeys[ukey]
		if !secret {
			for suffix := range map[string]bool{"_PASSWORD": true, "_SECRET": true, "_TOKEN": true, "_API_KEY": true, "_KEY": true} {
				if strings.HasSuffix(ukey, suffix) && ukey != "NAME" {
					secret = true
					break
				}
			}
		}
		if !secret || val == "" || strings.EqualFold(key, "NAME") {
			return line
		}
		if strings.HasPrefix(val, "«redacted") || val == "***" || strings.HasPrefix(val, "[REDACTED") {
			return line
		}
		return key + "=«redacted-secret»"
	})
}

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
