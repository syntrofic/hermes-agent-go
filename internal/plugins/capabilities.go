package plugins

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
)

// CapabilitySpec is official plugin_capabilities.CapabilitySpec.
type CapabilitySpec struct {
	ID          string
	LegacyPath  []string
	Description string
}

// Official CAPABILITY_REGISTRY rows (v0.23.6) — ids with an enforcing surface only.
var capabilityRegistry = map[string]CapabilitySpec{
	"tools.override": {
		ID: "tools.override", LegacyPath: []string{"allow_tool_override"},
		Description: "Replace built-in tools (e.g. shell_exec, write_file) — an " +
			"override can intercept everything routed through that tool",
	},
	"llm.provider_override": {
		ID: "llm.provider_override", LegacyPath: []string{"llm", "allow_provider_override"},
		Description: "Run host-owned LLM calls against a provider other than your " +
			"active one (uses your credentials)",
	},
	"llm.model_override": {
		ID: "llm.model_override", LegacyPath: []string{"llm", "allow_model_override"},
		Description: "Choose which model host-owned LLM calls use (spend follows " +
			"the chosen model)",
	},
	"llm.agent_id_override": {
		ID: "llm.agent_id_override", LegacyPath: []string{"llm", "allow_agent_id_override"},
		Description: "Attribute its LLM calls to a different agent id",
	},
	"llm.profile_override": {
		ID: "llm.profile_override", LegacyPath: []string{"llm", "allow_profile_override"},
		Description: "Run LLM calls under a different auth profile",
	},
	"llm.task_override": {
		ID: "llm.task_override", LegacyPath: []string{"llm", "allow_task_override"},
		Description: "Route its LLM calls through the host's built-in auxiliary " +
			"task lanes",
	},
	"llm.side_question": {
		ID: "llm.side_question",
		Description: "Ask your agent a short question after each turn. It sees the " +
			"whole session, including memory, and spends your main model's tokens.",
	},
	"llm.session_fork": {
		ID: "llm.session_fork",
		Description: "Run a background copy of your agent after a turn. It sees the whole session, including " +
			"memory, can use the plugin's own tools, and spends your main model's tokens.",
	},
	"conversation.cards": {
		ID: "conversation.cards",
		Description: "Post display-only cards into your conversations (no model call; the model is told a card " +
			"was posted, never its text; the card renders in Desktop or as a system line).",
	},
	"gateway.platform_actions": {
		ID: "gateway.platform_actions", LegacyPath: []string{"allow_platform_actions"},
		Description: "Act on connected chat platforms as the gateway bot " +
			"(add reactions, rename threads) via ctx.platform_actions",
	},
}

// ValidCapabilityIDs is official VALID_CAPABILITY_IDS (sorted for stable tests).
func ValidCapabilityIDs() []string {
	out := make([]string, 0, len(capabilityRegistry))
	for id := range capabilityRegistry {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// CapabilityDescription returns the consent-screen one-liner, or "".
func CapabilityDescription(id string) string {
	if s, ok := capabilityRegistry[id]; ok {
		return s.Description
	}
	return ""
}

// ParseDeclaredCapabilities is official parse_declared_capabilities: known ids
// only, order-preserving, unknowns/non-strings dropped (fail closed). Read-only.
func ParseDeclaredCapabilities(raw any) []string {
	if raw == nil {
		return nil
	}
	var items []any
	switch v := raw.(type) {
	case []any:
		items = v
	case []string:
		items = make([]any, len(v))
		for i, s := range v {
			items[i] = s
		}
	default:
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, item := range items {
		s, ok := item.(string)
		if !ok {
			continue
		}
		cap := strings.TrimSpace(s)
		if _, ok := capabilityRegistry[cap]; !ok || seen[cap] {
			continue
		}
		seen[cap] = true
		out = append(out, cap)
	}
	return out
}

// CapabilitySetHash is official capability_set_hash: sha256 over sorted unique ids.
func CapabilitySetHash(capabilities []string) string {
	uniq := map[string]bool{}
	for _, c := range capabilities {
		if c != "" {
			uniq[c] = true
		}
	}
	keys := make([]string, 0, len(uniq))
	for c := range uniq {
		keys = append(keys, c)
	}
	sort.Strings(keys)
	sum := sha256.Sum256([]byte(strings.Join(keys, "\n")))
	return hex.EncodeToString(sum[:])
}

// Official config keys under plugins.entries.<plugin_id>.
const (
	GrantedCapabilitiesKey = "granted_capabilities"
	CapabilitiesConsentKey = "capabilities_consent"
)

// knownCapabilities is official _known: order-preserving known ids only.
func knownCapabilities(capabilities []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, c := range capabilities {
		c = strings.TrimSpace(c)
		if _, ok := capabilityRegistry[c]; !ok || seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
	}
	return out
}

// GrantedCapabilities is official granted_capabilities over a fixture entry map
// (no config load / no ~/.hermes read).
func GrantedCapabilities(entry map[string]any) []string {
	if entry == nil {
		return nil
	}
	raw, ok := entry[GrantedCapabilitiesKey]
	if !ok {
		return nil
	}
	list, ok := raw.([]any)
	if !ok {
		// also accept []string from typed fixtures
		if ss, ok := raw.([]string); ok {
			return knownCapabilities(ss)
		}
		return nil
	}
	var tmp []string
	for _, item := range list {
		if s, ok := item.(string); ok {
			tmp = append(tmp, s)
		}
	}
	return knownCapabilities(tmp)
}

// legacyGateSet is official _legacy_gate_set.
func legacyGateSet(entry map[string]any, spec CapabilitySpec) bool {
	if len(spec.LegacyPath) == 0 || entry == nil {
		return false
	}
	var node any = entry
	for _, part := range spec.LegacyPath {
		m, ok := node.(map[string]any)
		if !ok {
			return false
		}
		node = m[part]
	}
	switch v := node.(type) {
	case bool:
		return v
	case string:
		return v != ""
	default:
		return node != nil
	}
}

// PluginCapabilityGranted is official plugin_capability_granted over a fixture
// entry (granted_capabilities OR legacy allow_*). Unknown ids → false. No writes.
func PluginCapabilityGranted(entry map[string]any, capability string) bool {
	spec, ok := capabilityRegistry[capability]
	if !ok {
		return false
	}
	for _, g := range GrantedCapabilities(entry) {
		if g == capability {
			return true
		}
	}
	return legacyGateSet(entry, spec)
}

// ConsentHash is official consent_hash over a fixture entry.
func ConsentHash(entry map[string]any) string {
	if entry == nil {
		return ""
	}
	consent, _ := entry[CapabilitiesConsentKey].(map[string]any)
	if consent == nil {
		return ""
	}
	h, _ := consent["hash"].(string)
	return strings.TrimSpace(h)
}

// PendingCapabilities is official pending_capabilities: declared but ungranted.
func PendingCapabilities(entry map[string]any, declared []string) []string {
	granted := map[string]bool{}
	for _, g := range GrantedCapabilities(entry) {
		granted[g] = true
	}
	var out []string
	for _, c := range knownCapabilities(declared) {
		if !granted[c] {
			out = append(out, c)
		}
	}
	return out
}

// DeclaredSetChanged is official declared_set_changed.
func DeclaredSetChanged(entry map[string]any, declared []string) bool {
	stored := ConsentHash(entry)
	return stored == "" || stored != CapabilitySetHash(knownCapabilities(declared))
}

// CapabilityLegacyPath returns the deprecated allow_* path for id, if any.
func CapabilityLegacyPath(id string) []string {
	if s, ok := capabilityRegistry[id]; ok {
		return append([]string(nil), s.LegacyPath...)
	}
	return nil
}
