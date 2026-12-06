package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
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

func scanOptsFromEnv(env Env) skills.ScanOpts {
	return skills.ScanOpts{
		HermesHome: env.HermesHome,
		Home:       env.Home,
		Cwd:        env.Cwd,
		Quarantine: env.SkillQuarantine,
	}
}

func skillFailLocate(err *skills.LocateError) string {
	extra := map[string]any{}
	if err.Extra != nil {
		extra = err.Extra
	}
	return skillFail(err.Message, extra)
}

// SkillView loads a skill's SKILL.md or a contained linked file from the official
// search roots (trusted project, local, create_dir, external_dirs). Qualified
// "plugin:skill" names resolve via plugins.FindPluginSkillMD; unknown plugins fall
// through to the category/skill tree. Preprocess and deps install stay deferred.
func SkillView(args map[string]any, env Env) string {
	name := strings.TrimSpace(argString(args, "name", ""))
	if name == "" {
		return skillFail("Skill name must be a string.", map[string]any{"hint": skillLookupHint})
	}
	if err := skillLookupPathError(name); err != "" {
		return skillFail(err, map[string]any{"hint": skillLookupHint})
	}
	localCategory := ""
	if strings.Contains(name, ":") {
		served, fallthroughName := resolvePluginSkill(name, strings.TrimSpace(argString(args, "file_path", "")), env)
		if served != "" {
			return served
		}
		localCategory = fallthroughName
		if localCategory != "" {
			if err := skillLookupPathError(localCategory); err != "" {
				return skillFail(err, map[string]any{"hint": skillLookupHint})
			}
		}
	}
	opts := scanOptsFromEnv(env)
	locateName := name
	if localCategory != "" {
		locateName = localCategory
	}
	loc, lerr := skills.Locate(opts, locateName, true)
	if lerr != nil {
		return skillFailLocate(lerr)
	}
	skillDir, skillMD := loc.Dir, loc.MD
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
	// Offer-time environment/apps gates are bypassed on explicit load.
	// Official skill_view still refuses a host-platform mismatch and a disabled skill.
	front, _ := skills.ParseFrontmatter(text)
	if !skills.MatchesPlatform(skills.SkillPlatforms(front), opts.Platform) {
		return skillFail(skills.PlatformMessage(name), map[string]any{"readiness_status": skills.PlatformUnsupported})
	}
	if skills.IsDisabledName(opts, skillName, loc.RelativePath) {
		return skillFail(skills.DisabledMessage(skillName), nil)
	}
	if filePath := strings.TrimSpace(argString(args, "file_path", "")); filePath != "" {
		return serveSkillFile(skillDir, filePath, name)
	}
	rel := skills.ViewRelPath(skillMD, skillsDir(env))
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

// resolvePluginSkill mirrors tools.skills_tool._resolve_plugin_skill.
// Returns (json, "") when answered; ("", "ns/bare") to fall through; ("", "") on hard fail already encoded...
// Actually hard fails return (json, "").
func resolvePluginSkill(name, filePath string, env Env) (served string, localCategory string) {
	namespace, bare := plugins.ParseQualifiedName(name)
	if namespace == "plugin" && strings.Contains(bare, ":") {
		name = bare
		namespace, bare = plugins.ParseQualifiedName(name)
	}
	if !plugins.IsValidNamespace(namespace) {
		return skillFail(fmt.Sprintf("Invalid namespace '%s' in '%s'. Namespaces must match [a-zA-Z0-9_-]+.", namespace, name), nil), ""
	}
	homeDir := env.HermesHome
	if homeDir == "" {
		homeDir = strings.TrimSpace(os.Getenv("HERMES_HOME"))
	}
	qualified := namespace + ":" + bare
	md := plugins.FindPluginSkillMD(qualified, homeDir)
	if md == "" {
		// Official lazy-loads the active memory provider into the PM; we only pick up
		// filesystem skills under that provider (no Python import).
		if plugins.ActiveMemoryProvider(homeDir) == namespace || plugins.MemoryProviderNamespaceExists(namespace, homeDir) {
			md = plugins.FindMemoryProviderSkillMD(namespace, bare, homeDir)
		}
	}
	if md != "" {
		return servePluginSkill(md, namespace, bare, filePath, env), ""
	}
	if plugins.PluginNamespaceExists(namespace, homeDir) || plugins.MemoryProviderNamespaceExists(namespace, homeDir) {
		avail := plugins.ListPluginSkillBares(namespace, homeDir)
		if len(avail) == 0 {
			avail = plugins.ListMemoryProviderSkillBares(namespace, homeDir)
		}
		availQ := make([]any, 0, len(avail))
		for _, s := range avail {
			availQ = append(availQ, namespace+":"+s)
		}
		return skillFail(fmt.Sprintf("Skill '%s' not found in plugin '%s'.", bare, namespace), map[string]any{
			"available_skills": availQ,
			"hint":             fmt.Sprintf("The '%s' plugin provides %d skill(s).", namespace, len(avail)),
		}), ""
	}
	if bare != "" {
		return "", namespace + "/" + bare
	}
	return "", ""
}

func servePluginSkill(skillMD, namespace, bare, filePath string, env Env) string {
	qualified := namespace + ":" + bare
	skillDir := filepath.Dir(skillMD)
	content, err := os.ReadFile(skillMD)
	if err != nil {
		return skillFail(fmt.Sprintf("Failed to read skill '%s': %s", qualified, err.Error()), nil)
	}
	text := strings.TrimPrefix(string(content), "\ufeff")
	front, _ := skills.ParseFrontmatter(text)
	opts := scanOptsFromEnv(env)
	if !skills.MatchesPlatform(skills.SkillPlatforms(front), opts.Platform) {
		return skillFail(fmt.Sprintf("Skill '%s' is not supported on this platform.", qualified),
			map[string]any{"readiness_status": skills.PlatformUnsupported})
	}
	if skills.IsDisabledName(opts, qualified) {
		return skillFail(fmt.Sprintf("Skill '%s' is disabled.", qualified), nil)
	}
	if filePath != "" {
		return serveSkillFile(skillDir, filePath, qualified)
	}
	desc := ""
	if v, ok := front["description"]; ok && v != nil {
		desc = strings.TrimSpace(fmt.Sprint(v))
	}
	if len(desc) > 1024 {
		desc = desc[:1021] + "..."
	}
	siblings := plugins.ListPluginSkillBares(namespace, env.HermesHome)
	banner := ""
	var sibNames []string
	for _, s := range siblings {
		if s != bare {
			sibNames = append(sibNames, s)
		}
	}
	if len(sibNames) > 0 {
		banner = fmt.Sprintf("[Bundle context: This skill is part of the '%s' plugin.\nSibling skills: %s.\nUse qualified form to invoke siblings (e.g. %s:%s).]\n\n",
			namespace, strings.Join(sibNames, ", "), namespace, sibNames[0])
	} else {
		banner = fmt.Sprintf("[Bundle context: This skill is part of the '%s' plugin.]\n\n", namespace)
	}
	linked := pluginSkillLinkedFiles(skillDir)
	res := map[string]any{
		"success":          true,
		"name":             qualified,
		"content":          banner + text,
		"description":      desc,
		"linked_files":     linked,
		"readiness_status": "available",
		"skill_dir":        skillDir,
	}
	return officialJSON(res)
}

func pluginSkillLinkedFiles(skillRoot string) any {
	groups := []string{"references", "templates", "assets", "scripts"}
	linked := map[string][]string{}
	for _, cat := range groups {
		base := filepath.Join(skillRoot, cat)
		var files []string
		_ = filepath.Walk(base, func(p string, info os.FileInfo, err error) error {
			if err != nil || info == nil || info.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(skillRoot, p)
			if err != nil {
				return nil
			}
			files = append(files, filepath.ToSlash(rel))
			return nil
		})
		if len(files) > 0 {
			sort.Strings(files)
			linked[cat] = files
		}
	}
	if len(linked) == 0 {
		return nil
	}
	return linked
}
