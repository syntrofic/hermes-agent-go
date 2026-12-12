package config

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

var envRefOnlyRe = regexp.MustCompile(`^\$\{[^}]+\}$`)

// IsEnvReference reports a whole-string ${VAR} / ${env:VAR} template.
func IsEnvReference(text string) bool {
	return envRefOnlyRe.MatchString(text)
}

// ConfigPathAPIKeyEnv is config_path_api_key_env for the paths we port today.
func ConfigPathAPIKeyEnv(parts []string) string {
	if len(parts) >= 1 && strings.EqualFold(parts[len(parts)-1], "api_key") {
		head := parts[:len(parts)-1]
		if len(head) == 1 && strings.EqualFold(head[0], "model") {
			return "HERMES_MODEL_API_KEY"
		}
		if len(head) == 1 && strings.EqualFold(head[0], "delegation") {
			return "HERMES_DELEGATION_API_KEY"
		}
		if len(head) == 2 && strings.EqualFold(head[0], "auxiliary") {
			return auxAPIKeyEnv(head[1])
		}
		if len(head) == 2 && strings.EqualFold(head[0], "providers") {
			return providerNameKeyEnv(head[1])
		}
	}
	return ""
}

func auxAPIKeyEnv(task string) string {
	if task == "delegation" {
		return "HERMES_DELEGATION_API_KEY"
	}
	slug := strings.ToUpper(task)
	return "AUXILIARY_" + slug + "_API_KEY"
}

func providerNameKeyEnv(name string) string {
	// Keep similarly spelled provider IDs separate and never overwrite a
	// built-in env variable with a matching name.
	slug := regexp.MustCompile(`[^A-Z0-9]+`).ReplaceAllString(strings.ToUpper(name), "_")
	slug = strings.Trim(slug, "_")
	if slug == "" {
		slug = "CUSTOM"
	}
	hash := sha256.Sum256([]byte(name))
	return fmt.Sprintf("HERMES_PROVIDER_%s_%X_API_KEY", slug, hash[:4])
}

// ConfigSetSecretValue routes a credential set into .env and returns the
// ${VAR} reference to store in config.yaml. note is printed before the Set line.
func ConfigSetSecretValue(key string, value any, _ *pyval.Map) (any, string, error) {
	text, ok := value.(string)
	if !ok {
		return value, "", nil
	}
	envName := ConfigPathAPIKeyEnv(SplitKeyPath(key))
	if envName == "" {
		return value, "", nil
	}
	if IsEnvReference(text) {
		return value, "", nil
	}
	if err := SaveEnvValue(envName, text); err != nil {
		return nil, "", invalid("✗ " + err.Error())
	}
	ref := "${" + envName + "}"
	note := fmt.Sprintf("  (secret saved to .env as %s; config.yaml stores the reference %s)", envName, ref)
	return ref, note, nil
}
