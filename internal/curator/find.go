package curator

// FindSkillDirForLock is the directory key tools.skill_manager_tool._find_skill resolves
// (directory name / local categorized path / unique frontmatter name). Used by lock/unlock.

import (
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/skills"
)

// FindSkill is official _find_skill → the skill directory, or "".
func FindSkill(name string) string {
	opts := scanOpts()
	roots := skills.ManageRoots(opts)
	if len(roots) == 0 {
		return ""
	}
	local := skillsDir()
	categorized := strings.ContainsAny(name, `/\`)
	var display []string
	seenDisp := map[string]bool{}
	for _, r := range roots {
		for _, md := range skills.IterSkillIndexFiles(r.Dir) {
			parent := filepath.Dir(md)
			if filepath.Base(parent) == name {
				return parent
			}
			if categorized && local != "" && skills.UnderRoot(parent, local) {
				rel, err := filepath.Rel(local, parent)
				if err == nil && filepath.ToSlash(rel) == filepath.ToSlash(name) {
					return parent
				}
			}
			text, err := readText(md)
			if err != nil {
				continue
			}
			fm, _ := skills.ParseFrontmatter(text)
			n, _ := fm["name"].(string)
			if n != name {
				continue
			}
			key := md
			if r, err := filepath.EvalSymlinks(md); err == nil {
				key = r
			}
			if seenDisp[key] {
				continue
			}
			seenDisp[key] = true
			display = append(display, parent)
		}
	}
	if len(display) == 1 {
		return display[0]
	}
	return ""
}
