package plugins

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// sessionEnvNameRE mirrors plugins_session_env._NAME_RE.
var sessionEnvNameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

const sessionEnvNamesInvalid = "session env names must be valid environment variable names outside HERMES_*"

// SessionEnvKey is official _env_key: upper-case on Windows, else unchanged.
func SessionEnvKey(name string, windows bool) string {
	if windows {
		return strings.ToUpper(name)
	}
	return name
}

// ValidateSessionEnvNames is the name-admission half of register_session_env
// (no resolver call, no lock, no registration). Empty / non-string / bad
// pattern / HERMES_* → official ValueError text.
func ValidateSessionEnvNames(names any) string {
	list, ok := normalizeSessionEnvNames(names)
	if !ok || len(list) == 0 {
		return sessionEnvNamesInvalid
	}
	for _, n := range list {
		if n == "" || !sessionEnvNameRE.MatchString(n) || strings.HasPrefix(strings.ToUpper(n), "HERMES_") {
			return sessionEnvNamesInvalid
		}
	}
	return ""
}

func normalizeSessionEnvNames(names any) ([]string, bool) {
	switch v := names.(type) {
	case nil:
		return nil, false
	case string:
		return []string{v}, true
	case []string:
		out := make([]string, len(v))
		copy(out, v)
		return out, true
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			s, ok := item.(string)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	default:
		return nil, false
	}
}

// SessionEnvKeysFromNames maps declared names through SessionEnvKey.
// Call only after ValidateSessionEnvNames succeeds.
func SessionEnvKeysFromNames(names []string, windows bool) map[string]struct{} {
	keys := make(map[string]struct{}, len(names))
	for _, n := range names {
		keys[SessionEnvKey(n, windows)] = struct{}{}
	}
	return keys
}

// SessionEnvHeld is a fixture registration row for clash checks (no live registry).
type SessionEnvHeld struct {
	Scope string
	Owner string // empty → typography "another plugin"
	Keys  map[string]struct{}
}

// SessionEnvClashReason is official clash ValueError typography.
func SessionEnvClashReason(clashKey, holder string) string {
	who := holder
	if who == "" {
		who = "another plugin"
	}
	return fmt.Sprintf("session env %s is already registered by %s", pyQuote(clashKey), pyQuote(who))
}

// FindSessionEnvClash is the clash half of register_session_env over fixture
// held rows. Returns clashKey, holder, true when refused. Does not register.
func FindSessionEnvClash(scope, owner string, keys map[string]struct{}, held []SessionEnvHeld) (clashKey, holder string, clash bool) {
	var candidates []string
	var holders []string
	for _, row := range held {
		if row.Scope != scope || row.Owner == owner {
			continue
		}
		for k := range keys {
			if _, ok := row.Keys[k]; ok {
				candidates = append(candidates, k)
				holders = append(holders, row.Owner)
			}
		}
	}
	if len(candidates) == 0 {
		return "", "", false
	}
	// Official: next(((min(keys & held), holder) ...)) — lexicographic min key.
	bestI := 0
	for i := 1; i < len(candidates); i++ {
		if candidates[i] < candidates[bestI] {
			bestI = i
		}
	}
	return candidates[bestI], holders[bestI], true
}

// HookSourceOf is official _hook_source_of shape: (plugin name, resolved path)
// or ok=false when source is empty. No module import/exec; path is filepath.Clean
// of the provided fixture string only.
func HookSourceOf(name, source string) (pluginName, resolved string, ok bool) {
	source = strings.TrimSpace(source)
	if source == "" {
		return "", "", false
	}
	resolved = filepath.Clean(source)
	if abs, err := filepath.Abs(resolved); err == nil {
		resolved = abs
	}
	return name, resolved, true
}
