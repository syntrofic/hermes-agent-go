package tools

import (
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

const skillLookupHint = "Use a skill name or relative path within the skills directory."

var skillLinkedSpecs = []struct {
	sub       string
	globs     []string
	recursive bool
	filesOnly bool
}{
	{"references", []string{"*.md"}, false, false},
	{"templates", []string{"*.md", "*.py", "*.yaml", "*.yml", "*.json", "*.tex", "*.sh"}, true, false},
	{"assets", []string{"*"}, true, true},
	{"scripts", []string{"*.py", "*.sh", "*.bash", "*.js", "*.ts", "*.rb"}, false, false},
}

func skillFail(err string, extra map[string]any) string {
	out := map[string]any{"success": false, "error": err}
	for k, v := range extra {
		out[k] = v
	}
	return officialJSON(out)
}

func skillLookupPathError(name string) string {
	if strings.TrimSpace(name) == "" {
		return "Skill name must be a string."
	}
	cand := strings.TrimSpace(name)
	if filepath.IsAbs(cand) || isWindowsAbs(cand) {
		return "Skill name must be a relative path within the skills directory."
	}
	if hasTraversalComponent(cand) {
		return "Skill name cannot contain '..' path traversal components."
	}
	return ""
}

func isWindowsAbs(p string) bool {
	if len(p) >= 2 && unicode.IsLetter(rune(p[0])) && p[1] == ':' {
		return true
	}
	return strings.HasPrefix(p, `\\`)
}

func hasTraversalComponent(p string) bool {
	p = strings.ReplaceAll(p, `\`, "/")
	for _, c := range strings.Split(p, "/") {
		if c == ".." {
			return true
		}
	}
	return false
}

func skillsDir(env Env) string {
	if env.HermesHome != "" {
		return filepath.Join(env.HermesHome, "skills")
	}
	if v := strings.TrimSpace(os.Getenv("HERMES_HOME")); v != "" {
		return filepath.Join(v, "skills")
	}
	return ""
}

// SkillView loads a local skill's SKILL.md or a contained linked file.
// Plugin namespaces, preprocess, and deps install are deferred.
func SkillView(args map[string]any, env Env) string {
	name := strings.TrimSpace(argString(args, "name", ""))
	if name == "" {
		return skillFail("Skill name must be a string.", map[string]any{"hint": skillLookupHint})
	}
	if err := skillLookupPathError(name); err != "" {
		return skillFail(err, map[string]any{"hint": skillLookupHint})
	}
	if strings.Contains(name, ":") {
		return skillFail("Plugin-qualified skill names (plugin:skill) are not implemented yet in hermes-agent-go.",
			map[string]any{"hint": skillLookupHint})
	}
	root := skillsDir(env)
	if root == "" || !dirExists(root) {
		return skillFail("Skills directory does not exist yet. It will be created on first install.", nil)
	}
	skillDir, skillMD, amb, errMsg := locateSkill(root, name)
	if errMsg != "" {
		return errMsg
	}
	if amb {
		return skillFail("Skill name collision for '"+name+"': "+ambMsg(name),
			map[string]any{"hint": "Pass the exact relative path instead of the bare name, or rename one of the colliding skills so each name is unique."})
	}
	if skillMD == "" {
		avail := listSkillNames(root, 20)
		return skillFail("Skill '"+name+"' not found.", map[string]any{
			"available_skills": avail,
			"hint":             "Use skills_list to see all available skills",
		})
	}
	filePath := strings.TrimSpace(argString(args, "file_path", ""))
	if filePath != "" {
		return serveSkillFile(skillDir, filePath, name)
	}
	content, err := os.ReadFile(skillMD)
	if err != nil {
		return skillFail("Failed to read skill '"+name+"': "+err.Error(), nil)
	}
	text := strings.TrimPrefix(string(content), "\ufeff")
	fm := parseFrontmatter(text)
	skillName := strOr(fm["name"], filepath.Base(skillDir))
	if skillName == "" {
		skillName = filepath.Base(skillDir)
	}
	rel, _ := filepath.Rel(root, skillMD)
	rel = filepath.ToSlash(rel)
	linked := skillLinkedFiles(skillDir)
	res := map[string]any{
		"success":        true,
		"name":           skillName,
		"description":    fm["description"],
		"tags":           parseTags(fm["tags"]),
		"related_skills": parseTags(fm["related_skills"]),
		"content":        text,
		"path":           rel,
		"skill_dir":      skillDir,
	}
	if len(linked) > 0 {
		res["linked_files"] = linked
		res["usage_hint"] = "To view linked files, call skill_view(name, file_path) where file_path is e.g. 'references/api.md' or 'assets/config.yaml'"
	} else {
		res["linked_files"] = nil
		res["usage_hint"] = nil
	}
	return officialJSON(res)
}

func ambMsg(name string) string {
	return "2 different skills share this name in the same skills directory tier; refusing to guess."
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func locateSkill(root, name string) (skillDir, skillMD string, ambiguous bool, errJSON string) {
	var cands [][2]string
	seen := map[string]bool{}
	add := func(sd, smd string) {
		res, err := filepath.EvalSymlinks(smd)
		if err != nil {
			res = smd
		}
		if seen[res] {
			return
		}
		seen[res] = true
		cands = append(cands, [2]string{sd, smd})
	}
	// direct path under root
	direct := filepath.Join(root, filepath.FromSlash(name))
	if st, err := os.Stat(direct); err == nil && st.IsDir() {
		md := filepath.Join(direct, "SKILL.md")
		if fileExists(md) {
			add(direct, md)
		}
	}
	// recursive by directory name or frontmatter name
	_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		if info.Name() != "SKILL.md" {
			return nil
		}
		parent := filepath.Dir(p)
		if filepath.Base(parent) == name {
			add(parent, p)
			return nil
		}
		b, rerr := os.ReadFile(p)
		if rerr != nil {
			return nil
		}
		fm := parseFrontmatter(strings.TrimPrefix(string(b), "\ufeff"))
		if fm["name"] == name {
			add(parent, p)
		}
		return nil
	})
	if len(cands) > 1 {
		// identical copies of the same path already deduped; distinct dirs → refuse
		return "", "", true, ""
	}
	if len(cands) == 1 {
		return cands[0][0], cands[0][1], false, ""
	}
	return "", "", false, ""
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

func serveSkillFile(skillRoot, filePath, label string) string {
	hint := "Use a relative path within the skill directory"
	if hasTraversalComponent(filePath) {
		return skillFail("Path traversal ('..') is not allowed.", map[string]any{"hint": hint})
	}
	target := filepath.Join(skillRoot, filepath.FromSlash(filePath))
	if msg := validateWithinDir(target, skillRoot); msg != "" {
		return skillFail(msg, map[string]any{"hint": hint})
	}
	st, err := os.Lstat(target)
	if err != nil || !st.Mode().IsRegular() {
		return skillFail("File '"+filePath+"' not found in skill '"+label+"'.", map[string]any{
			"available_files": availableSkillFiles(skillRoot),
			"hint":            "Use one of the available file paths listed above",
		})
	}
	// Follow symlink only if the resolved path stays inside the skill dir.
	if st.Mode()&os.ModeSymlink != 0 {
		if msg := validateWithinDir(target, skillRoot); msg != "" {
			return skillFail(msg, map[string]any{"hint": hint})
		}
		res, rerr := filepath.EvalSymlinks(target)
		if rerr != nil {
			return skillFail("File '"+filePath+"' not found in skill '"+label+"'.", map[string]any{"hint": hint})
		}
		if msg := validateWithinDir(res, skillRoot); msg != "" {
			return skillFail(msg, map[string]any{"hint": hint})
		}
	}
	b, err := os.ReadFile(target)
	if err != nil {
		return skillFail("Failed to read '"+filePath+"': "+err.Error(), nil)
	}
	return officialJSON(map[string]any{
		"success":   true,
		"name":      label,
		"file":      filePath,
		"content":   strings.TrimPrefix(string(b), "\ufeff"),
		"file_type": filepath.Ext(target),
	})
}

func validateWithinDir(path, root string) string {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "Path escapes allowed directory: " + err.Error()
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		// if the path doesn't exist yet or is a dangling symlink, still resolve clean
		resolved, err = filepath.Abs(path)
		if err != nil {
			return "Path escapes allowed directory: " + err.Error()
		}
		// EvalSymlinks failed — if it's a symlink, treat as escape (official resolve)
		if st, lerr := os.Lstat(path); lerr == nil && st.Mode()&os.ModeSymlink != 0 {
			return "Path escapes allowed directory: " + errString(err)
		}
	}
	absRoot, _ = filepath.EvalSymlinks(absRoot)
	rel, err := filepath.Rel(absRoot, resolved)
	if err != nil || strings.HasPrefix(rel, "..") || rel == ".." {
		return "Path escapes allowed directory: " + path + " is not inside " + absRoot
	}
	return ""
}

func errString(err error) string {
	if err != nil {
		return err.Error()
	}
	return "symlink escape"
}

func skillLinkedFiles(skillDir string) map[string][]string {
	out := map[string][]string{}
	for _, spec := range skillLinkedSpecs {
		base := filepath.Join(skillDir, spec.sub)
		if _, err := os.Stat(base); err != nil {
			continue
		}
		var found []string
		for _, g := range spec.globs {
			var matches []string
			if spec.recursive {
				_ = filepath.Walk(base, func(p string, info os.FileInfo, err error) error {
					if err != nil || info == nil {
						return nil
					}
					ok, _ := filepath.Match(g, info.Name())
					if g == "*" {
						ok = true
					}
					if !ok || (spec.filesOnly && !info.Mode().IsRegular()) {
						return nil
					}
					if info.IsDir() && g != "*" {
						return nil
					}
					if info.Mode().IsRegular() || !spec.filesOnly {
						if info.Mode().IsRegular() {
							rel, _ := filepath.Rel(skillDir, p)
							found = append(found, filepath.ToSlash(rel))
						}
					}
					return nil
				})
			} else {
				matches, _ = filepath.Glob(filepath.Join(base, g))
				for _, p := range matches {
					st, err := os.Stat(p)
					if err != nil || !st.Mode().IsRegular() {
						continue
					}
					rel, _ := filepath.Rel(skillDir, p)
					found = append(found, filepath.ToSlash(rel))
				}
			}
		}
		if len(found) > 0 {
			out[spec.sub] = uniqueStrings(found)
		}
	}
	return out
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func availableSkillFiles(skillDir string) map[string][]string {
	groups := map[string][]string{}
	support := map[string]bool{"references": true, "templates": true, "assets": true, "scripts": true}
	exts := map[string]bool{".md": true, ".py": true, ".yaml": true, ".yml": true, ".json": true, ".tex": true, ".sh": true}
	_ = filepath.Walk(skillDir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info == nil || !info.Mode().IsRegular() || info.Name() == "SKILL.md" {
			return nil
		}
		rel, _ := filepath.Rel(skillDir, p)
		rel = filepath.ToSlash(rel)
		top := strings.SplitN(rel, "/", 2)[0]
		key := "other"
		if support[top] {
			key = top
		} else if exts[filepath.Ext(p)] {
			key = "other"
		} else {
			return nil
		}
		groups[key] = append(groups[key], rel)
		return nil
	})
	return groups
}

func listSkillNames(root string, capN int) []string {
	var names []string
	_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() || info.Name() != "SKILL.md" {
			return nil
		}
		names = append(names, filepath.Base(filepath.Dir(p)))
		return nil
	})
	if len(names) > capN {
		names = names[:capN]
	}
	return names
}

func parseFrontmatter(content string) map[string]string {
	out := map[string]string{}
	if !strings.HasPrefix(strings.TrimLeft(content, "\ufeff"), "---") {
		return out
	}
	body := strings.TrimLeft(content, "\ufeff")
	rest := strings.TrimPrefix(body, "---")
	rest = strings.TrimLeft(rest, "\r\n")
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return out
	}
	block := rest[:end]
	for _, line := range strings.Split(block, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		out[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return out
}

func parseTags(v string) []string {
	v = strings.TrimSpace(v)
	if v == "" {
		return []string{}
	}
	if strings.HasPrefix(v, "[") && strings.HasSuffix(v, "]") {
		v = v[1 : len(v)-1]
	}
	var out []string
	for _, t := range strings.Split(v, ",") {
		t = strings.TrimSpace(t)
		t = strings.Trim(t, `"'`)
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}

func strOr(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}
