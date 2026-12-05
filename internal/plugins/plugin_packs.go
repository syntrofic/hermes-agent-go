package plugins

import (
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Official plugin_packs.py constants.
const MaxPackBytes = 1 * 1024 * 1024

var (
	exactSHARe   = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)
	secretKeyRE  = regexp.MustCompile(`(?i)(token|secret|password|passwd|api[_-]?key|private[_-]?key|credential|auth)`)
	reservedEntryKeys = map[string]struct{}{
		"granted_capabilities": {}, "capabilities_consent": {},
	}
)

// PackError is official PackError message typography (as error string).
type PackError struct{ Msg string }

func (e *PackError) Error() string { return e.Msg }

func packErrorf(format string, args ...any) error {
	return &PackError{Msg: fmt.Sprintf(format, args...)}
}

// PackPluginEntry is official PackPluginEntry.
type PackPluginEntry struct {
	Ref    string
	Name   string
	Repo   string
	Subdir string
}

// Display is official PackPluginEntry.display.
func (e PackPluginEntry) Display() string {
	base := e.Name
	if base == "" {
		base = e.Repo
	}
	if base == "" {
		base = "?"
	}
	if e.Repo != "" && e.Subdir != "" {
		return e.Repo + "/" + e.Subdir
	}
	return base
}

// InstallIdentifier is official install_identifier (nil → "").
func (e PackPluginEntry) InstallIdentifier() string {
	if e.Repo == "" {
		return ""
	}
	if e.Subdir != "" {
		return e.Repo + "/" + e.Subdir
	}
	return e.Repo
}

// PluginPack is official PluginPack (parsed, validated).
type PluginPack struct {
	Name        string
	Description string
	Author      string
	Version     string
	Plugins     []PackPluginEntry
	Config      map[string]map[string]any
	Skills      []string
}

// ForbiddenKeyReason is official _forbidden_key_reason: "reserved" / "secret" / "".
func ForbiddenKeyReason(key string) string {
	if _, ok := reservedEntryKeys[key]; ok || strings.HasPrefix(key, "allow_") {
		return "reserved"
	}
	if secretKeyRE.MatchString(key) {
		return "secret"
	}
	return ""
}

// FirstForbiddenKey is official _first_forbidden_key: dotted path + reason.
func FirstForbiddenKey(value any, path string) (keyPath, reason string) {
	switch v := value.(type) {
	case map[string]any:
		for key, child := range v {
			if reason := ForbiddenKeyReason(key); reason != "" {
				return path + key, reason
			}
			if kp, r := FirstForbiddenKey(child, path+key+"."); kp != "" {
				return kp, r
			}
		}
	case map[any]any:
		return FirstForbiddenKey(asStringKeyedMap(v), path)
	case []any:
		for _, child := range v {
			if kp, r := FirstForbiddenKey(child, path); kp != "" {
				return kp, r
			}
		}
	}
	return "", ""
}

// StripForbiddenKeys is official _strip_forbidden_keys (export sanitize).
func StripForbiddenKeys(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := map[string]any{}
		for key, child := range v {
			if ForbiddenKeyReason(key) != "" {
				continue
			}
			if child != nil {
				switch child.(type) {
				case string, int, int64, float64, bool, []any, map[string]any, map[any]any:
				default:
					continue
				}
			}
			out[key] = StripForbiddenKeys(child)
		}
		return out
	case map[any]any:
		return StripForbiddenKeys(asStringKeyedMap(v))
	case []any:
		out := make([]any, len(v))
		for i, child := range v {
			out[i] = StripForbiddenKeys(child)
		}
		return out
	default:
		return v
	}
}

// ValidateConfigSeed is official validate_config_seed.
func ValidateConfigSeed(pluginID string, seed any) (map[string]any, error) {
	m, ok := seed.(map[string]any)
	if !ok {
		if am, ok := seed.(map[any]any); ok {
			m = asStringKeyedMap(am)
		} else {
			return nil, packErrorf("Pack config for plugin '%s' must be a mapping of plugins.entries.%s keys.", pluginID, pluginID)
		}
	}
	for key := range m {
		if strings.TrimSpace(key) == "" {
			return nil, packErrorf("Pack config for plugin '%s' has an invalid key: %q.", pluginID, key)
		}
	}
	if kp, reason := FirstForbiddenKey(m, ""); kp != "" {
		if reason == "reserved" {
			return nil, packErrorf("Pack config for plugin '%s' sets reserved key "+
				"'%s': packs cannot pre-grant capabilities or trust gates. "+
				"Capability consent happens interactively at install time.", pluginID, kp)
		}
		return nil, packErrorf("Pack config for plugin '%s' sets secret-shaped key "+
			"'%s': secrets never travel in packs. Declare the secret in "+
			"the plugin's requires_env instead — it is prompted at install.", pluginID, kp)
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out, nil
}

// ParsePack is official parse_pack over fixture YAML text (no network fetch).
func ParsePack(text, source string) (*PluginPack, error) {
	if source == "" {
		source = "<pack>"
	}
	var raw any
	if err := yaml.Unmarshal([]byte(text), &raw); err != nil {
		return nil, packErrorf("Pack %s is not valid YAML: %v", source, err)
	}
	root := asStringKeyedMap(raw)
	if len(root) == 0 && raw != nil {
		if _, ok := raw.(map[string]any); !ok {
			if _, ok := raw.(map[any]any); !ok {
				return nil, packErrorf("Pack %s must be a YAML mapping.", source)
			}
		}
	}
	if raw == nil {
		return nil, packErrorf("Pack %s must be a YAML mapping.", source)
	}
	if _, ok := raw.(map[string]any); !ok {
		if _, ok := raw.(map[any]any); !ok {
			return nil, packErrorf("Pack %s must be a YAML mapping.", source)
		}
	}
	meta := root
	if p, ok := root["pack"].(map[string]any); ok {
		meta = p
	} else if p := asStringKeyedMap(root["pack"]); len(p) > 0 && root["pack"] != nil {
		if _, isMap := root["pack"].(map[string]any); isMap || isAnyMap(root["pack"]) {
			meta = p
		}
	}
	name, _ := meta["name"].(string)
	if strings.TrimSpace(name) == "" {
		return nil, packErrorf("Pack %s is missing a 'name'.", source)
	}
	pluginsRaw, ok := root["plugins"].([]any)
	if !ok || len(pluginsRaw) == 0 {
		return nil, packErrorf("Pack %s must declare a non-empty 'plugins' list.", source)
	}
	entries := make([]PackPluginEntry, 0, len(pluginsRaw))
	for i, item := range pluginsRaw {
		e, err := parsePackEntry(item, packEntryLabel(item, i))
		if err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	configRaw := root["config"]
	if configRaw == nil {
		configRaw = map[string]any{}
	}
	configMap := asStringKeyedMap(configRaw)
	if configRaw != nil && !isMap(configRaw) {
		return nil, packErrorf("Pack %s 'config' must be a mapping of plugin id → settings.", source)
	}
	config := map[string]map[string]any{}
	for pid, seed := range configMap {
		validated, err := ValidateConfigSeed(pid, seed)
		if err != nil {
			return nil, err
		}
		config[pid] = validated
	}
	var skills []string
	if skillsRaw := root["skills"]; skillsRaw != nil {
		list, ok := skillsRaw.([]any)
		if !ok {
			return nil, packErrorf("Pack %s 'skills' must be a list of skill ids.", source)
		}
		for _, s := range list {
			if t := strings.TrimSpace(fmt.Sprint(s)); t != "" && fmt.Sprint(s) != "<nil>" {
				skills = append(skills, t)
			}
		}
	}
	return &PluginPack{
		Name: strings.TrimSpace(name), Description: fmt.Sprint(nilToEmpty(meta["description"])),
		Author: fmt.Sprint(nilToEmpty(meta["author"])), Version: fmt.Sprint(nilToEmpty(meta["version"])),
		Plugins: entries, Config: config, Skills: skills,
	}, nil
}

func isMap(v any) bool {
	switch v.(type) {
	case map[string]any, map[any]any:
		return true
	default:
		return false
	}
}

func isAnyMap(v any) bool {
	_, ok := v.(map[any]any)
	return ok
}

func nilToEmpty(v any) any {
	if v == nil {
		return ""
	}
	return v
}

func packEntryLabel(item any, index int) string {
	if m := asStringKeyedMap(item); len(m) > 0 || isMap(item) {
		if label, _ := m["name"].(string); strings.TrimSpace(label) != "" {
			return "'" + strings.TrimSpace(label) + "'"
		}
		if label, _ := m["repo"].(string); strings.TrimSpace(label) != "" {
			return "'" + strings.TrimSpace(label) + "'"
		}
	}
	return fmt.Sprintf("#%d", index+1)
}

func parsePackEntry(item any, label string) (PackPluginEntry, error) {
	m := asStringKeyedMap(item)
	if !isMap(item) {
		return PackPluginEntry{}, packErrorf("Pack plugin entry %s must be a mapping.", label)
	}
	var entryName string
	if n, ok := m["name"].(string); ok {
		if strings.TrimSpace(n) == "" {
			return PackPluginEntry{}, packErrorf("Pack plugin entry %s has an invalid 'name'.", label)
		}
		entryName = strings.TrimSpace(n)
	} else if m["name"] != nil {
		return PackPluginEntry{}, packErrorf("Pack plugin entry %s has an invalid 'name'.", label)
	}
	entryRepo, _ := m["repo"].(string)
	if entryRepo == "" {
		entryRepo, _ = m["source"].(string)
	}
	if entryRepo != "" {
		entryRepo = strings.TrimPrefix(entryRepo, "github:")
		entryRepo = strings.TrimSpace(entryRepo)
		if entryRepo == "" {
			entryRepo = ""
		}
	}
	if entryName == "" && entryRepo == "" {
		return PackPluginEntry{}, packErrorf("Pack plugin entry %s needs either 'name' (community "+
			"index) or 'repo' (owner/repo or git URL).", label)
	}
	ref, _ := m["ref"].(string)
	if ref == "" {
		ref, _ = m["version"].(string)
	}
	ref = strings.TrimSpace(ref)
	if !exactSHARe.MatchString(ref) {
		return PackPluginEntry{}, packErrorf("Pack plugin entry %s has ref %q: refs must be "+
			"exact 40-character commit SHAs (tags and branch names are "+
			"rejected — pin the commit for reproducible installs).", label, ref)
	}
	var subdir string
	if s, ok := m["subdir"].(string); ok {
		s = strings.Trim(s, "/")
		if s == "" {
			return PackPluginEntry{}, packErrorf("Pack plugin entry %s has an invalid 'subdir'.", label)
		}
		subdir = s
	} else if m["subdir"] != nil {
		return PackPluginEntry{}, packErrorf("Pack plugin entry %s has an invalid 'subdir'.", label)
	}
	return PackPluginEntry{
		Ref: strings.ToLower(ref), Name: entryName, Repo: entryRepo, Subdir: subdir,
	}, nil
}

// RefuseNonHTTPSPackURL is the official load_pack scheme gate (no fetch).
func RefuseNonHTTPSPackURL(pathOrURL string) error {
	lower := strings.ToLower(pathOrURL)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "file://") || strings.HasPrefix(lower, "ftp://") {
		return packErrorf("Pack URLs must use https:// (or pass a local file path).")
	}
	return nil
}
