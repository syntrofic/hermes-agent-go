package config

import (
	"os"
	"regexp"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// ${VAR} or ${env:VAR} (Hermes _ENV_REF_RE).
var envRefRe = regexp.MustCompile(`\$\{([^}]+)\}`)
var nonEnvSecretRefRe = regexp.MustCompile(`^[a-z][a-z0-9_-]*:`)

func envRefVarName(ref string) (string, bool) {
	ref = strings.TrimSpace(ref)
	if strings.HasPrefix(ref, "env:") {
		name := strings.TrimSpace(ref[len("env:"):])
		if name == "" {
			return "", false
		}
		return name, true
	}
	if strings.Contains(ref, ":") && nonEnvSecretRefRe.MatchString(ref) {
		return "", false
	}
	return ref, true
}

func expandString(s string) string {
	return envRefRe.ReplaceAllStringFunc(s, func(raw string) string {
		m := envRefRe.FindStringSubmatch(raw)
		inner := strings.TrimSpace(m[1])
		name, ok := envRefVarName(inner)
		if !ok {
			return raw
		}
		val, found := os.LookupEnv(name)
		if found {
			return val
		}
		return raw
	})
}

// ExpandEnvVars recursively expands ${VAR} / ${env:VAR} in string values (keys untouched).
func ExpandEnvVars(v any) any {
	switch x := v.(type) {
	case string:
		return expandString(x)
	case *pyval.Map:
		m := pyval.NewMap()
		for _, k := range x.Keys {
			m.Set(k, ExpandEnvVars(x.M[k]))
		}
		return m
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = ExpandEnvVars(e)
		}
		return out
	}
	return v
}
