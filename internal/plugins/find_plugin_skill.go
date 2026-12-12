package plugins

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

// ParseQualifiedName splits "namespace:skill" at the first colon.
func ParseQualifiedName(name string) (namespace, bare string) {
	ns, rest, ok := strings.Cut(name, ":")
	if !ok {
		return "", name
	}
	return ns, rest
}

func IsValidNamespace(candidate string) bool {
	return candidate != "" && skillNamespaceRE.MatchString(candidate)
}

// SkillRegistration records the owner, so a slug collision cannot give
// another plugin's instructions to a saved agent-plugin-<slug>-<hash> name.
type SkillRegistration struct {
	Key, Name, Path, Legacy string
	Portable                bool
}

type SkillRegistry map[string]SkillRegistration

// DiscoverSkills builds the file-backed portion of PluginManager's registry.
// No plugin code is loaded. Skills from inactive memory providers are absent.
func DiscoverSkills(homeDir string) SkillRegistry {
	if strings.TrimSpace(homeDir) == "" {
		homeDir = home.Dir()
	}
	reg := SkillRegistry{}
	sel, err := ReadSelection(homeDir)
	if err != nil {
		return reg
	}
	root := UserPluginsDir(homeDir)
	provider := ActiveMemoryProvider(homeDir)
	for _, e := range DiscoverAll(homeDir) {
		if e.Source == "entrypoint" || Status(e, sel.Enabled, sel.Disabled, nil, root) != "enabled" || !IsPluginDir(e.Dir) {
			continue
		}
		if st, err := os.Lstat(e.Dir); err != nil || !st.IsDir() {
			continue
		}
		if e.Key == "memory" || strings.HasPrefix(e.Key, "memory/") {
			if provider != e.Name {
				continue
			}
		}
		portable := isPortablePluginDir(e.Dir)
		for _, bare := range listPluginSkillBareNames(e.Dir) {
			if ValidateSkillName(bare, e.Name) != "" {
				continue
			}
			q := SkillQualifiedName(e.Name, portable, bare)
			if old, ok := reg[q]; ok && (portable || old.Portable && old.Key != e.Key) {
				continue
			}
			md := filepath.Join(e.Dir, "skills", bare, "SKILL.md")
			entry := SkillRegistration{Key: e.Key, Name: q, Path: md, Portable: portable}
			if portable {
				b, err := os.ReadFile(md)
				if err != nil {
					continue
				}
				front, err := parsePortableSkillFrontmatter(string(b))
				if err != nil || validSkillFrontmatter(front, bare) != "" {
					continue
				}
				entry.Legacy = PortableDataNamespace(e.Key) + ":" + bare
			}
			reg[q] = entry
		}
	}
	for bare, md := range memoryProviderSkills(provider, homeDir) {
		q := provider + ":" + bare
		if _, exists := reg[q]; !exists {
			reg[q] = SkillRegistration{Key: provider, Name: q, Path: md}
		}
	}
	return reg
}

func (r SkillRegistry) Resolve(qualified string) (SkillRegistration, bool) {
	if strings.HasPrefix(qualified, "agent-plugin-") {
		for _, entry := range r {
			if entry.Legacy == qualified {
				return entry, true
			}
		}
	}
	entry, ok := r[qualified]
	return entry, ok
}

func (r SkillRegistry) Names() []string {
	var names []string
	for q := range r {
		names = append(names, q)
	}
	sort.Strings(names)
	return names
}

func (r SkillRegistry) BareNames(namespace string) []string {
	var names []string
	for q := range r {
		if bare, ok := strings.CutPrefix(q, namespace+":"); ok {
			names = append(names, bare)
		}
	}
	sort.Strings(names)
	return names
}

func FindPluginSkillMD(qualified, homeDir string) string {
	entry, _ := DiscoverSkills(homeDir).Resolve(qualified)
	return entry.Path
}

func ListPluginSkillBares(namespace, homeDir string) []string {
	return DiscoverSkills(homeDir).BareNames(namespace)
}

// A plugin with no registered skills does not shadow local category:skill.
func PluginNamespaceExists(namespace, homeDir string) bool {
	return len(ListPluginSkillBares(namespace, homeDir)) != 0
}
