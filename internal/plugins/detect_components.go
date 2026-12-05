package plugins

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Official plugins_cmd_inspect._MANIFEST_MAX_BYTES.
const InspectManifestMaxBytes = 256 * 1024

var agentPayloadFiles = []string{"__init__.py", "dashboard/manifest.json"}

// InspectComponents is the result of official detect_components.
type InspectComponents struct {
	Agent     bool   `json:"agent"`
	Desktop   bool   `json:"desktop"`
	AgentName string `json:"agent_name,omitempty"`
}

// InspectFailure is official _failure shape (read-only helper; no clone).
func InspectFailure(error string, warnings []string, insecure bool) map[string]any {
	return map[string]any{
		"ok": false, "agent": false, "desktop": false,
		"warnings": warnings, "insecure": insecure, "error": error,
	}
}

// ReadInspectManifest is official _read_manifest: small regular non-symlink
// file only; parse failure / oversize → empty map. format is "yaml" or "json".
func ReadInspectManifest(path, format string) map[string]any {
	if path == "" {
		return map[string]any{}
	}
	st, err := os.Lstat(path)
	if err != nil {
		return map[string]any{}
	}
	if st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() || st.Size() > InspectManifestMaxBytes {
		return map[string]any{}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return map[string]any{}
	}
	var data any
	switch format {
	case "json":
		if err := json.Unmarshal(raw, &data); err != nil {
			return map[string]any{}
		}
	default:
		if err := yaml.Unmarshal(raw, &data); err != nil {
			return map[string]any{}
		}
	}
	switch data.(type) {
	case map[string]any, map[any]any:
		return asStringKeyedMap(data)
	default:
		return map[string]any{}
	}
}

// ManifestDisplayName is official _manifest_name.
func ManifestDisplayName(data map[string]any) string {
	if data == nil {
		return ""
	}
	name, _ := data["name"].(string)
	return strings.TrimSpace(name)
}

// YamlShipsAgentPayload is official _yaml_ships_agent_payload.
func YamlShipsAgentPayload(root string, manifest map[string]any) bool {
	for _, rel := range agentPayloadFiles {
		st, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
		if err == nil && st.Mode().IsRegular() {
			return true
		}
	}
	if manifest == nil {
		return false
	}
	if locales := manifest["provides_locales"]; locales != nil {
		st, err := os.Stat(filepath.Join(root, "locales"))
		if err == nil && st.IsDir() {
			// non-empty declaration (list/map/string) counts like official bool(manifest.get(...))
			switch v := locales.(type) {
			case string:
				return strings.TrimSpace(v) != ""
			case []any:
				return len(v) > 0
			case map[string]any:
				return len(v) > 0
			default:
				return true
			}
		}
	}
	return false
}

// DetectComponents is official detect_components over a fixture plugin root.
// No git / no clone / no import — filesystem + manifest text only.
func DetectComponents(root, fallbackName string) InspectComponents {
	var yamlPath string
	for _, n := range []string{"plugin.yaml", "plugin.yml"} {
		p := filepath.Join(root, n)
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			yamlPath = p
			break
		}
	}
	yamlManifest := map[string]any{}
	if yamlPath != "" {
		yamlManifest = ReadInspectManifest(yamlPath, "yaml")
	}
	portable := filepath.Join(root, "plugin.json")
	portableExists := false
	if st, err := os.Stat(portable); err == nil && st.Mode().IsRegular() {
		portableExists = true
	}
	agent := (yamlPath != "" && YamlShipsAgentPayload(root, yamlManifest)) || portableExists
	desktop := false
	if st, err := os.Stat(filepath.Join(root, "plugin.js")); err == nil && st.Mode().IsRegular() {
		desktop = true
	}
	if !desktop {
		if st, err := os.Stat(filepath.Join(root, "desktop", "plugin.js")); err == nil && st.Mode().IsRegular() {
			desktop = true
		}
	}
	out := InspectComponents{Agent: agent, Desktop: desktop}
	if agent {
		name := ManifestDisplayName(yamlManifest)
		if name == "" && portableExists {
			name = ManifestDisplayName(ReadInspectManifest(portable, "json"))
		}
		if name == "" {
			name = fallbackName
		}
		out.AgentName = name
	}
	return out
}

// IsPortablePluginDir is official _is_portable_plugin_dir: plugin.json only
// (native plugin.yaml wins → false).
func IsPortablePluginDir(dirPath string) bool {
	st, err := os.Stat(dirPath)
	if err != nil || !st.IsDir() {
		return false
	}
	if NativeManifestFile(dirPath) != "" {
		return false
	}
	return HasPortableManifest(dirPath)
}

// TriStateFlag is official _tri_state_flag: yes → true, no → false, neither → ok=false.
func TriStateFlag(yes, no bool) (value bool, set bool) {
	if yes {
		return true, true
	}
	if no {
		return false, true
	}
	return false, false
}

// AskYes is official _ask_yes over an explicit answer string (no stdin).
// True for y/yes (case-insensitive, trimmed); else false.
func AskYes(answer string) bool {
	s := strings.ToLower(strings.TrimSpace(answer))
	return s == "y" || s == "yes"
}
