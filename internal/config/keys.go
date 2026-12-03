package config

import (
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/argparse"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

var openDictTop = []string{
	"providers", "credential_pool_strategies", "mcp_servers", "hooks", "quick_commands",
	"personalities", "command_allowlist", "model_catalog", "channel_prompts", "server_actions",
	"secrets", "goals", "loops",
}
var schemaDefinedDict = []string{
	"discord", "telegram", "slack", "whatsapp", "signal", "mattermost",
	"matrix", "bluebubbles", "email", "sms", "sessions", "checkpoints", "plugins",
}
var extraKnownRoots = []string{
	"custom_providers", "fallback_model", "mcp_servers", "image_gen", "video_gen", "plugins",
	"smart_model_routing", "platform_toolsets", "known_plugin_toolsets", "known_builtin_toolsets",
	"tool_gateway_declined_tools", "group_sessions_per_user", "thread_sessions_per_user",
	"stt_echo_transcripts", "reset_triggers", "always_log_local", "filter_silence_narration",
	"multiplex_profiles", "profile_routes", "platforms", "require_mention",
	"unauthorized_dm_behavior", "signal", "allow_all_users", "timeouts",
}

var leftCoreTerminalKeys = map[string]string{
	"terminal.singularity_image": "TERMINAL_SINGULARITY_IMAGE",
}

func setOf(ss ...[]string) map[string]bool {
	m := map[string]bool{}
	for _, group := range ss {
		for _, s := range group {
			m[s] = true
		}
	}
	return m
}

func openSubkeyTop() map[string]bool {
	return setOf(openDictTop, schemaDefinedDict, []string{"custom_providers"})
}

// KnownTopLevelKeys is _known_top_level_keys.
func KnownTopLevelKeys() map[string]bool {
	m := openSubkeyTop()
	for _, k := range extraKnownRoots {
		m[k] = true
	}
	for _, k := range Defaults().Keys {
		m[k] = true
	}
	return m
}

func inList(s string, xs []string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// ValidateKey is _validate_config_key (schema walk only; runtime-read keys not yet fully ported).
// Returns (known, suggestion).
func ValidateKey(key string) (bool, string) {
	if key == "" {
		return false, ""
	}
	segs := SplitKeyPath(key)
	top := segs[0]
	if strings.HasPrefix(top, "_") || top == "platforms" {
		return true, ""
	}
	if _, ok := leftCoreTerminalKeys[key]; ok {
		return true, ""
	}
	known := KnownTopLevelKeys()
	if !known[top] {
		sug := suggestClosest(top, keysOf(known))
		if sug == "" {
			return false, ""
		}
		rest := strings.Join(segs[1:], ".")
		if rest != "" {
			return false, sug + "." + rest
		}
		return false, sug
	}
	if openSubkeyTop()[top] {
		return true, ""
	}
	node, _ := Defaults().Get(top)
	consumed := []string{top}
	for _, seg := range segs[1:] {
		if seg == "platforms" {
			return true, ""
		}
		m, ok := node.(*pyval.Map)
		if !ok || m == nil || len(m.Keys) == 0 {
			return true, ""
		}
		if _, exists := m.M[seg]; !exists {
			rest := strings.Join(segs[len(consumed):], ".")
			restTop := SplitKeyPath(rest)[0]
			if (containsKey(Defaults(), restTop) || openSubkeyTop()[restTop]) && knownOnly(rest) {
				return false, rest
			}
			sib := suggestClosest(seg, m.Keys)
			if sib != "" {
				return false, strings.Join(append(consumed, sib), ".")
			}
			return false, ""
		}
		consumed = append(consumed, seg)
		node = m.M[seg]
	}
	return true, ""
}

func knownOnly(key string) bool {
	ok, _ := ValidateKey(key)
	return ok
}

func containsKey(m *pyval.Map, k string) bool {
	_, ok := m.Get(k)
	return ok
}

func keysOf(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func suggestClosest(key string, candidates []string) string {
	// python: difflib.get_close_matches(key, sorted(candidates), n=1, cutoff=0.6)
	sorted := append([]string(nil), candidates...)
	// insertion sort is fine; use a simple sort
	for i := 0; i < len(sorted); i++ {
		for j := i + 1; j < len(sorted); j++ {
			if sorted[j] < sorted[i] {
				sorted[i], sorted[j] = sorted[j], sorted[i]
			}
		}
	}
	m := argparse.GetCloseMatches(key, sorted, 1, 0.6)
	if len(m) == 0 {
		return ""
	}
	return m[0]
}

// IsWrongPrefixSuggestion is _is_wrong_prefix_suggestion.
func IsWrongPrefixSuggestion(key, suggestion string) bool {
	if suggestion == "" {
		return false
	}
	ks, ss := SplitKeyPath(key), SplitKeyPath(suggestion)
	if len(ss) >= len(ks) {
		return false
	}
	tail := ks[len(ks)-len(ss):]
	for i := range ss {
		if tail[i] != ss[i] {
			return false
		}
	}
	ok, _ := ValidateKey(suggestion)
	return ok
}

// DefaultValueForKey is _default_value_for_key (simple walk, not greedy).
func DefaultValueForKey(dotted string) (any, bool) {
	node := any(Defaults())
	for _, p := range SplitKeyPath(dotted) {
		m, ok := node.(*pyval.Map)
		if !ok {
			return nil, false
		}
		v, exists := m.Get(p)
		if !exists {
			return nil, false
		}
		node = v
	}
	if _, isMap := node.(*pyval.Map); isMap {
		return nil, false
	}
	return node, true
}
