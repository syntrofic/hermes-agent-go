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

// memoryProviderSkills narrows lazy loading to the active provider.
// Paths come from the directory listing, never from the model's bare name.
func memoryProviderSkills(namespace, homeDir string) map[string]string {
	if !IsValidNamespace(namespace) || ActiveMemoryProvider(homeDir) != namespace {
		return nil
	}
	if homeDir == "" {
		homeDir = home.Dir()
	}
	sel, err := ReadSelection(homeDir)
	if err != nil || listed(Identity("memory/"+namespace, namespace), sel.Disabled) {
		return nil
	}
	roots := []string{}
	if bundled := strings.TrimSpace(os.Getenv("HERMES_BUNDLED_MEMORY_PLUGINS")); bundled != "" {
		roots = append(roots, bundled)
	}
	roots = append(roots, filepath.Join(UserPluginsDir(homeDir), "memory"), UserPluginsDir(homeDir))
	for _, root := range roots {
		if st, err := os.Lstat(root); err != nil || !st.IsDir() {
			continue
		}
		dir := filepath.Join(root, namespace)
		if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
			continue
		}
		result := map[string]string{}
		for _, bare := range listPluginSkillBareNames(dir) {
			if ValidateSkillName(bare, namespace) == "" {
				result[bare] = filepath.Join(dir, "skills", bare, "SKILL.md")
			}
		}
		return result
	}
	return nil
}

func FindMemoryProviderSkillMD(namespace, bare, homeDir string) string {
	return memoryProviderSkills(namespace, homeDir)[bare]
}

func MemoryProviderNamespaceExists(namespace, homeDir string) bool {
	return memoryProviderSkills(namespace, homeDir) != nil
}

func ListMemoryProviderSkillBares(namespace, homeDir string) []string {
	var out []string
	for bare := range memoryProviderSkills(namespace, homeDir) {
		out = append(out, bare)
	}
	sort.Strings(out)
	return out
}
