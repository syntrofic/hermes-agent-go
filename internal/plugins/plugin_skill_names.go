package plugins

import (
	"os"
	"path/filepath"
	"sort"
)

// PluginSkillNames returns sorted qualified names ("ns:skill") for skills shipped by
// enabled plugins under home (layout: <plugin>/skills/<skill>/SKILL.md). Empty home
// uses home.Dir().
//
// Mirrors official get_plugin_manager().list_plugin_skill_metadata() name list for
// curator usage_report provenance=plugin. Curator keeps an injectable
// `var PluginSkillNames func() []string`; cmd wires this enumerator into it (no
// parallel public discovery API):
//
//	curator.PluginSkillNames = func() []string { return plugins.PluginSkillNames("") }
//
// Native register()-only skills are not visible here (Go does not import plugin
// code); filesystem portable/native skills trees are.
func PluginSkillNames(homeDir string) []string {
	return DiscoverSkills(homeDir).Names()
}

func isPortablePluginDir(dir string) bool {
	st, err := os.Lstat(filepath.Join(dir, "plugin.json"))
	return nativeManifestFile(dir) == "" && err == nil && st.Mode().IsRegular() && st.Mode()&os.ModeSymlink == 0
}

// listPluginSkillBareNames lists skill directory names under pluginDir/skills that
// contain a regular in-root SKILL.md (same admission shape as portable discovery).
func listPluginSkillBareNames(pluginDir string) []string {
	skillsRoot := filepath.Join(pluginDir, "skills")
	st, err := os.Lstat(skillsRoot)
	if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.IsDir() || !underDir(pluginDir, skillsRoot) {
		return nil
	}
	ents, err := os.ReadDir(skillsRoot)
	if err != nil {
		return nil
	}
	var names []string
	for _, ent := range ents {
		name := ent.Name()
		child := filepath.Join(skillsRoot, name)
		cst, err := os.Lstat(child)
		if err != nil || !cst.IsDir() || cst.Mode()&os.ModeSymlink != 0 {
			continue
		}
		skillMD := filepath.Join(child, "SKILL.md")
		mst, err := os.Lstat(skillMD)
		if err != nil || mst.Mode()&os.ModeSymlink != 0 || !mst.Mode().IsRegular() || !underDir(pluginDir, skillMD) {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
