package plugins

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

// ParseQualifiedName splits "namespace:skill" → (namespace, bare); without ":" → ("", name).
func ParseQualifiedName(name string) (namespace, bare string) {
	ns, rest, ok := strings.Cut(strings.TrimSpace(name), ":")
	if !ok {
		return "", name
	}
	return ns, rest
}

// IsValidNamespace mirrors agent.skill_utils.is_valid_namespace.
func IsValidNamespace(candidate string) bool {
	return candidate != "" && skillNamespaceRE.MatchString(candidate)
}

// FindPluginSkillMD returns the SKILL.md path for a qualified "ns:skill" name from the
// enabled plugins filesystem tree (same discovery as PluginSkillNames). Empty if missing.
// homeDir "" uses home.Dir().
func FindPluginSkillMD(qualified, homeDir string) string {
	qualified = strings.TrimSpace(qualified)
	if qualified == "" || !strings.Contains(qualified, ":") {
		return ""
	}
	if strings.TrimSpace(homeDir) == "" {
		homeDir = home.Dir()
	}
	sel, _ := ReadSelection(homeDir)
	pluginsRoot := UserPluginsDir(homeDir)
	active := map[string]struct{}{}
	for _, e := range DiscoverAll(homeDir) {
		if Status(e, sel.Enabled, sel.Disabled, active, pluginsRoot) != "enabled" {
			continue
		}
		if e.Dir == "" || !IsPluginDir(e.Dir) {
			continue
		}
		portable := isPortablePluginDir(e.Dir)
		nsBase := e.Name
		if nsBase == "" {
			nsBase = filepath.Base(e.Key)
		}
		for _, bare := range listPluginSkillBareNames(e.Dir) {
			q := SkillQualifiedName(nsBase, portable, bare)
			if q != qualified {
				continue
			}
			md := filepath.Join(e.Dir, "skills", bare, "SKILL.md")
			st, err := os.Lstat(md)
			if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
				return ""
			}
			return md
		}
	}
	return ""
}

// ListPluginSkillBares returns sorted bare skill names for an enabled plugin namespace.
func ListPluginSkillBares(namespace, homeDir string) []string {
	namespace = strings.TrimSpace(namespace)
	if namespace == "" {
		return nil
	}
	if strings.TrimSpace(homeDir) == "" {
		homeDir = home.Dir()
	}
	sel, _ := ReadSelection(homeDir)
	pluginsRoot := UserPluginsDir(homeDir)
	active := map[string]struct{}{}
	seen := map[string]struct{}{}
	var out []string
	for _, e := range DiscoverAll(homeDir) {
		if Status(e, sel.Enabled, sel.Disabled, active, pluginsRoot) != "enabled" {
			continue
		}
		if e.Dir == "" || !IsPluginDir(e.Dir) {
			continue
		}
		portable := isPortablePluginDir(e.Dir)
		nsBase := e.Name
		if nsBase == "" {
			nsBase = filepath.Base(e.Key)
		}
		// Match both plain and portable slug namespaces.
		nsPlain := nsBase
		nsPortable := PortableSlug(nsBase)
		if namespace != nsPlain && namespace != nsPortable {
			continue
		}
		if portable && namespace != nsPortable {
			continue
		}
		if !portable && namespace != nsPlain {
			continue
		}
		for _, bare := range listPluginSkillBareNames(e.Dir) {
			if _, ok := seen[bare]; ok {
				continue
			}
			seen[bare] = struct{}{}
			out = append(out, bare)
		}
	}
	sort.Strings(out)
	return out
}

// PluginNamespaceExists is true when list_plugin_skills would be non-empty OR the plugin
// is enabled even with zero skills (for "skill not found in plugin" vs fallthrough).
func PluginNamespaceExists(namespace, homeDir string) bool {
	namespace = strings.TrimSpace(namespace)
	if namespace == "" {
		return false
	}
	if strings.TrimSpace(homeDir) == "" {
		homeDir = home.Dir()
	}
	sel, _ := ReadSelection(homeDir)
	pluginsRoot := UserPluginsDir(homeDir)
	active := map[string]struct{}{}
	for _, e := range DiscoverAll(homeDir) {
		if Status(e, sel.Enabled, sel.Disabled, active, pluginsRoot) != "enabled" {
			continue
		}
		nsBase := e.Name
		if nsBase == "" {
			nsBase = filepath.Base(e.Key)
		}
		portable := isPortablePluginDir(e.Dir)
		if portable {
			if PortableSlug(nsBase) == namespace {
				return true
			}
		} else if nsBase == namespace {
			return true
		}
	}
	return false
}
