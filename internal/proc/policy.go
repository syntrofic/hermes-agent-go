package proc

import (
	_ "embed"
	"encoding/json"
	"strings"
)

// env_policy.json is dumped from official v0.23.6 by scripts/dump_env_policy.py on an empty
// home: terminal_backends.local_env_policy and hermes_cli._subprocess_compat tables.
//
//go:embed env_policy.json
var envPolicyJSON []byte

type envPolicy struct {
	ProviderBlocklist          []string          `json:"provider_blocklist"`
	AlwaysStrip                []string          `json:"always_strip"`
	PluginTerminalStrip        []string          `json:"plugin_terminal_strip"`
	AdapterSecretEnv           []string          `json:"adapter_secret_env"`
	OptionalEnvVars            []string          `json:"optional_env_vars"`
	CoreDeclaredEnvNames       []string          `json:"core_declared_env_names"`
	PlatformSecretSuffixes     []string          `json:"platform_secret_suffixes"`
	ForcePrefix                string            `json:"force_prefix"`
	BridgedMarkerPrefix        string            `json:"bridged_marker_prefix"`
	TerminalFirstPartyPrefixes []string          `json:"terminal_first_party_prefixes"`
	ActiveVenvMarkers          []string          `json:"active_venv_markers"`
	SupervisedIdentityVars     []string          `json:"supervised_identity_vars"`
	GatewayProfilePinEnv       string            `json:"gateway_profile_pin_env"`
	KanbanEnvKeys              []string          `json:"kanban_env_keys"`
	DelegatedChildEnvMarker    string            `json:"delegated_child_env_marker"`
	GitConfigOverrides         [][2]string       `json:"git_config_overrides"`
	GitConfigInjectPrefixes    []string          `json:"git_config_inject_prefixes"`
	GitLocationEnv             []string          `json:"git_location_env"`
	NoDriverDiffFlags          []string          `json:"no_driver_diff_flags"`
	DiffRenderingSubcommands   []string          `json:"diff_rendering_subcommands"`
	GitValueOpts               []string          `json:"git_value_opts"`
	NoLazyFetchEnv             map[string]string `json:"no_lazy_fetch_env"`
}

type nameSet map[string]struct{}

func setOf(names []string) nameSet {
	s := make(nameSet, len(names))
	for _, n := range names {
		s[n] = struct{}{}
	}
	return s
}

func (s nameSet) has(n string) bool { _, ok := s[n]; return ok }

func (s nameSet) union(o nameSet) nameSet {
	out := make(nameSet, len(s)+len(o))
	for k := range s {
		out[k] = struct{}{}
	}
	for k := range o {
		out[k] = struct{}{}
	}
	return out
}

var (
	pol               envPolicy
	providerBlocklist nameSet
	alwaysStripFolded nameSet
	pluginStripFolded nameSet
	adapterSecretEnv  nameSet
	optionalEnvVars   nameSet
	coreDeclaredUpper nameSet
	kanbanEnvKeys     nameSet
	gitValueOpts      nameSet
	diffRenderingSubs nameSet
)

func init() {
	if err := json.Unmarshal(envPolicyJSON, &pol); err != nil {
		panic("proc: bad env_policy.json: " + err.Error())
	}
	providerBlocklist = setOf(pol.ProviderBlocklist)
	alwaysStripFolded = setOf(pol.AlwaysStrip)
	up := make([]string, 0, len(pol.PluginTerminalStrip))
	for _, k := range pol.PluginTerminalStrip {
		up = append(up, strings.ToUpper(k))
	}
	pluginStripFolded = setOf(up)
	adapterSecretEnv = setOf(pol.AdapterSecretEnv)
	optionalEnvVars = setOf(pol.OptionalEnvVars)
	coreDeclaredUpper = setOf(pol.CoreDeclaredEnvNames)
	kanbanEnvKeys = setOf(pol.KanbanEnvKeys)
	gitValueOpts = setOf(pol.GitValueOpts)
	diffRenderingSubs = setOf(pol.DiffRenderingSubcommands)
}

func hasSecretSuffix(upper string) bool {
	for _, s := range pol.PlatformSecretSuffixes {
		if strings.HasSuffix(upper, s) {
			return true
		}
	}
	return false
}

// IsHermesInternalSecret ports local_env_policy._is_hermes_internal_secret: dynamic-name
// Hermes secrets (AUXILIARY_*_API_KEY/_BASE_URL, HERMES_MODEL/DELEGATION/CUSTOM_*/PROVIDER_*
// API keys, GATEWAY_RELAY_*_SECRET/_KEY/_TOKEN, HERMES_BRIDGED_* markers).
func IsHermesInternalSecret(key string) bool {
	u := strings.ToUpper(key)
	if strings.HasPrefix(u, pol.BridgedMarkerPrefix) {
		return true
	}
	if strings.HasPrefix(u, "AUXILIARY_") && (strings.HasSuffix(u, "_API_KEY") || strings.HasSuffix(u, "_BASE_URL")) {
		return true
	}
	if u == "HERMES_MODEL_API_KEY" || u == "HERMES_DELEGATION_API_KEY" ||
		((strings.HasPrefix(u, "HERMES_CUSTOM_") || strings.HasPrefix(u, "HERMES_PROVIDER_")) && strings.HasSuffix(u, "_API_KEY")) {
		return true
	}
	return strings.HasPrefix(u, "GATEWAY_RELAY_") &&
		(strings.HasSuffix(u, "_SECRET") || strings.HasSuffix(u, "_KEY") || strings.HasSuffix(u, "_TOKEN"))
}
