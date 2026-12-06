package plugins

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// ActiveMemoryProvider returns config memory.provider (trimmed), or "".
// Does not import or run provider code.
func ActiveMemoryProvider(homeDir string) string {
	if strings.TrimSpace(homeDir) == "" {
		homeDir = home.Dir()
	}
	user, err := config.LoadUser(filepath.Join(homeDir, "config.yaml"))
	if err != nil || user == nil {
		return ""
	}
	mem, ok := user.M["memory"].(*pyval.Map)
	if !ok {
		return ""
	}
	v, _ := mem.Get("provider")
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

// FindMemoryProviderSkillMD looks for SKILL.md under a memory provider's on-disk
// skills/<bare>/ tree (user/project plugins dirs, then HERMES_BUNDLED_MEMORY_PLUGINS
// when set). This is the pure-Go half of official load_memory_provider(register_skills=True)
// for providers that ship filesystem skills — it does NOT import or execute provider Python.
// register()-only skills still require a live PluginManager (deferred).
func FindMemoryProviderSkillMD(namespace, bare, homeDir string) string {
	namespace = strings.TrimSpace(namespace)
	bare = strings.TrimSpace(bare)
	if namespace == "" || bare == "" {
		return ""
	}
	if strings.TrimSpace(homeDir) == "" {
		homeDir = home.Dir()
	}
	for _, root := range memoryProviderRoots(homeDir) {
		md := filepath.Join(root, namespace, "skills", bare, "SKILL.md")
		st, err := os.Lstat(md)
		if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
			continue
		}
		return md
	}
	return ""
}

// MemoryProviderNamespaceExists is true when a provider directory named namespace exists
// under a memory provider root (no import).
func MemoryProviderNamespaceExists(namespace, homeDir string) bool {
	namespace = strings.TrimSpace(namespace)
	if namespace == "" {
		return false
	}
	if strings.TrimSpace(homeDir) == "" {
		homeDir = home.Dir()
	}
	for _, root := range memoryProviderRoots(homeDir) {
		dir := filepath.Join(root, namespace)
		st, err := os.Lstat(dir)
		if err == nil && st.IsDir() && st.Mode()&os.ModeSymlink == 0 {
			return true
		}
	}
	return false
}

func memoryProviderRoots(homeDir string) []string {
	var roots []string
	if b := strings.TrimSpace(os.Getenv("HERMES_BUNDLED_MEMORY_PLUGINS")); b != "" {
		roots = append(roots, b)
	}
	roots = append(roots, UserPluginsDir(homeDir))
	// Project plugins: .hermes/plugins under cwd — optional; DiscoverAll already covers user.
	return roots
}

// ListMemoryProviderSkillBares lists bare skill names under providerDir/skills (filesystem only).
func ListMemoryProviderSkillBares(namespace, homeDir string) []string {
	namespace = strings.TrimSpace(namespace)
	if namespace == "" {
		return nil
	}
	if strings.TrimSpace(homeDir) == "" {
		homeDir = home.Dir()
	}
	seen := map[string]struct{}{}
	var out []string
	for _, root := range memoryProviderRoots(homeDir) {
		for _, bare := range listPluginSkillBareNames(filepath.Join(root, namespace)) {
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
