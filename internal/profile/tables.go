package profile

import (
	_ "embed"
	"encoding/json"
	"regexp"
)

//go:embed data/profile_tables.json
var tablesJSON []byte

//go:embed data/channel_key_index.json
var channelKeyJSON []byte

var tables struct {
	ProfileDirs                []string `json:"profile_dirs"`
	CloneConfigFiles           []string `json:"clone_config_files"`
	CloneSubdirFiles           []string `json:"clone_subdir_files"`
	CloneAllStrip              []string `json:"clone_all_strip"`
	CloneAllDefaultExcludeRoot []string `json:"clone_all_default_exclude_root"`
	CloneAllHistoryExcludeRoot []string `json:"clone_all_history_exclude_root"`
	PlaceholderEnv             string   `json:"placeholder_env"`
	CredentialPaths            []string `json:"credential_paths"`
	PMRuntimeRootDirs          []string `json:"pm_runtime_root_dirs"`
	DefaultExportExcludeRoot   []string `json:"default_export_exclude_root"`
	StoreCopyRe                string   `json:"store_copy_re"`
	ExportCredentialFiles      []string `json:"export_credential_files"`
}

var channelKey struct {
	Platforms         []string            `json:"platforms"`
	Prefixes          [][]string          `json:"prefixes"` // [prefix, platform_id]
	Declared          map[string]string   `json:"declared"`
	Policy            []string            `json:"policy"`
	PolicyMarkers     []string            `json:"policy_markers"`
	Shared            map[string][]string `json:"shared"`
	EnableCredentials map[string][]string `json:"enable_credentials"`
	GatewayPolicyID   string              `json:"gateway_policy_id"`
	GatewayOwnerKeys  []string            `json:"gateway_owner_keys"`
}

var (
	policySet   map[string]bool
	markerList  []string
	envLineRe   = regexp.MustCompile(`(?m)^\s*(?:export\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*=`)
	storeCopyRe *regexp.Regexp
)

func init() {
	_ = json.Unmarshal(tablesJSON, &tables)
	_ = json.Unmarshal(channelKeyJSON, &channelKey)
	policySet = map[string]bool{}
	for _, k := range channelKey.Policy {
		policySet[k] = true
	}
	markerList = channelKey.PolicyMarkers
	if tables.StoreCopyRe != "" {
		storeCopyRe = regexp.MustCompile(`^(?:` + tables.StoreCopyRe + `)$`)
	}
}

const noBundledSkillsMarker = ".no-bundled-skills"
const noBundledSkillsText = "This profile opted out of bundled-skill seeding (`hermes profile create --no-skills`).\nDelete this file to re-enable sync on the next `hermes update`.\n"
