package tools

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/skills"
	"gopkg.in/yaml.v3"
)

const (
	maxSkillNameLength       = 64
	maxSkillDescriptionChars = 1024
	maxSkillContentChars     = 100_000
	maxSkillFileBytes        = 1_048_576
	skillIndexDescLimit      = 60
	skillBatchMaxOps         = 20
	skillNameRule            = "Use lowercase letters, numbers, hyphens, dots, and underscores."
	patchNeedsOldString      = "old_string is required for 'patch' and must be the EXACT text currently in the file. " +
		"Read the target file first (read_file on the skill's SKILL.md, or the file named by " +
		"file_path) and copy the snippet verbatim, then retry 'patch'. Do NOT fall back to " +
		"action='write_file' — that rewrites the entire file and destroys unrelated content."
	patchNeedsNewString = "new_string is required for 'patch'. Use an empty string to delete matched text."
	patchEitherOr       = "Pass EITHER content (full SKILL.md rewrite) OR old_string/new_string " +
		"(targeted replacement), not both."
)

var validSkillNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

var skillAllowedSubdirs = map[string]bool{
	"references": true, "templates": true, "scripts": true, "assets": true,
}

var essentialSkills = map[string]bool{"hermes-agent": true}

var frontmatterEndRE = regexp.MustCompile(`\n---\s*\n`)

func skillManageErr(msg string, extra map[string]any) string {
	out := map[string]any{"success": false, "error": msg}
	for k, v := range extra {
		out[k] = v
	}
	return officialJSON(out)
}

func skillShapeErr(msg string) string {
	return officialJSON(map[string]any{"error": msg, "success": false})
}

func validateSkillName(name string) string {
	if name == "" {
		return "Skill name is required."
	}
	if len(name) > maxSkillNameLength {
		return "Skill name exceeds " + commaInt(maxSkillNameLength) + " characters."
	}
	if !validSkillNameRE.MatchString(name) {
		return "Invalid skill name '" + name + "'. " + skillNameRule + " Must start with a letter or digit."
	}
	return ""
}

func validateSkillCategory(category string) string {
	category = strings.TrimSpace(category)
	if category == "" {
		return ""
	}
	invalid := "Invalid category '" + category + "'. " + skillNameRule + " Categories must be a single directory name."
	if strings.Contains(category, "/") || strings.Contains(category, `\`) {
		return invalid
	}
	if len(category) > maxSkillNameLength {
		return "Category exceeds " + commaInt(maxSkillNameLength) + " characters."
	}
	if !validSkillNameRE.MatchString(category) {
		return invalid
	}
	return ""
}

func validateSkillFilePath(filePath string) string {
	if filePath == "" {
		return "file_path is required."
	}
	if hasTraversalComponent(filePath) {
		return "Path traversal ('..') is not allowed."
	}
	parts := pathParts(filePath)
	if len(parts) > 0 && parts[len(parts)-1] == "SKILL.md" && (len(parts) == 1 || len(parts) == 2) {
		return ""
	}
	if len(parts) == 0 || !skillAllowedSubdirs[parts[0]] {
		return "File must be under one of: assets, references, scripts, templates. Got: '" + filePath + "'"
	}
	if len(parts) < 2 {
		return "Provide a file path, not just a directory. Example: '" + parts[0] + "/myfile.md'"
	}
	return ""
}

func pathParts(p string) []string {
	p = strings.ReplaceAll(strings.TrimSpace(p), `\`, "/")
	var out []string
	for _, c := range strings.Split(p, "/") {
		if c != "" && c != "." {
			out = append(out, c)
		}
	}
	return out
}

func validateFrontmatter(content string) string {
	if strings.TrimSpace(content) == "" {
		return "Content cannot be empty."
	}
	content = strings.TrimPrefix(content, "\ufeff")
	if !strings.HasPrefix(content, "---") {
		return "SKILL.md must start with YAML frontmatter (---). See existing skills for format."
	}
	rest := content[3:]
	loc := frontmatterEndRE.FindStringIndex(rest)
	if loc == nil {
		return "SKILL.md frontmatter is not closed. Ensure you have a closing '---' line."
	}
	var parsed any
	if err := yaml.Unmarshal([]byte(rest[:loc[0]]), &parsed); err != nil {
		return "YAML frontmatter parse error: " + err.Error()
	}
	m, ok := parsed.(map[string]any)
	if !ok {
		return "Frontmatter must be a YAML mapping (key: value pairs)."
	}
	for _, field := range []string{"name", "description"} {
		if _, ok := m[field]; !ok {
			return "Frontmatter must include '" + field + "' field."
		}
	}
	desc := fmt.Sprint(m["description"])
	if len(desc) > maxSkillDescriptionChars {
		return "Description exceeds " + commaInt(maxSkillDescriptionChars) + " characters."
	}
	body := rest[loc[1]:]
	if strings.TrimSpace(body) == "" {
		return "SKILL.md must have content after the frontmatter (instructions, procedures, etc.)."
	}
	return ""
}

func descriptionOf(content string) string {
	content = strings.TrimPrefix(content, "\ufeff")
	if !strings.HasPrefix(content, "---") {
		return ""
	}
	rest := content[3:]
	loc := frontmatterEndRE.FindStringIndex(rest)
	if loc == nil {
		return ""
	}
	var parsed map[string]any
	if err := yaml.Unmarshal([]byte(rest[:loc[0]]), &parsed); err != nil {
		return ""
	}
	return strings.Trim(strings.TrimSpace(fmt.Sprint(parsed["description"])), `'"`)
}

func descriptionBudgetError(content, before string, hasBefore bool) string {
	desc := descriptionOf(content)
	if len(desc) <= skillIndexDescLimit {
		return ""
	}
	if hasBefore && desc == descriptionOf(before) {
		return ""
	}
	return "Description is " + commaInt(len(desc)) + " chars; a skill description must fit the " +
		commaInt(skillIndexDescLimit) + "-char skill index (one sentence, trigger first, ends with a " +
		"period, without repeating the category name). The index clips anything longer. " +
		"Move detail into the skill body."
}

func validateContentSize(content, label string) string {
	if len(content) > maxSkillContentChars {
		return label + " content is " + commaInt(len(content)) + " characters (limit: " +
			commaInt(maxSkillContentChars) + "). Consider splitting into a smaller SKILL.md with supporting files in references/ or templates/."
	}
	return ""
}

func activeProfileName(env Env) string {
	home := env.HermesHome
	if home == "" {
		return "default"
	}
	abs, err := filepath.Abs(home)
	if err != nil {
		return "default"
	}
	// ~/.hermes/profiles/X -> X
	parts := pathParts(filepath.ToSlash(abs))
	for i := 0; i+1 < len(parts); i++ {
		if parts[i] == "profiles" {
			return parts[i+1]
		}
	}
	return "default"
}

func skillNotFoundError(env Env, name, suffix string) string {
	return "Skill '" + name + "' not found in active profile '" + activeProfileName(env) +
		"'. Use skills_list() to see available skills." + suffix
}

type skillLoc struct {
	Name string
	Dir  string
	MD   string
}

func findSkill(env Env, name string) *skillLoc {
	// Official _find_skill: local, create_dir, then external_dirs — not project.
	// Directory-name (and local-only categorized) matches win immediately; a unique
	// frontmatter name is a last resort; two display-name hits refuse to guess.
	opts := scanOptsFromEnv(env)
	roots := skills.ManageRoots(opts)
	if len(roots) == 0 {
		return nil
	}
	local := skillsDir(env)
	categorized := strings.ContainsAny(name, `/\`)
	var display []*skillLoc
	seenDisp := map[string]bool{}
	for _, r := range roots {
		for _, md := range skills.IterSkillIndexFiles(r.Dir) {
			parent := filepath.Dir(md)
			if filepath.Base(parent) == name {
				if validateWithinDir(parent, r.Dir) != "" {
					continue
				}
				return &skillLoc{Name: name, Dir: parent, MD: md}
			}
			if categorized && local != "" && skills.UnderRoot(parent, local) {
				rel, err := filepath.Rel(local, parent)
				if err == nil && filepath.ToSlash(rel) == filepath.ToSlash(name) {
					if validateWithinDir(parent, local) == "" {
						return &skillLoc{Name: name, Dir: parent, MD: md}
					}
				}
			}
			b, rerr := os.ReadFile(md)
			if rerr != nil {
				continue
			}
			fm := parseFrontmatter(strings.TrimPrefix(string(b), "\ufeff"))
			if fm["name"] != name {
				continue
			}
			key, err := filepath.EvalSymlinks(md)
			if err != nil {
				key = md
			}
			if seenDisp[key] {
				continue
			}
			seenDisp[key] = true
			if validateWithinDir(parent, r.Dir) != "" {
				continue
			}
			display = append(display, &skillLoc{Name: name, Dir: parent, MD: md})
		}
	}
	if len(display) == 1 {
		return display[0]
	}
	return nil
}

func resolveNewSkillDir(env Env, name, category string) string {
	base := skills.CreateBase(scanOptsFromEnv(env))
	if strings.TrimSpace(category) != "" {
		return filepath.Join(base, category, name)
	}
	return filepath.Join(base, name)
}

func resolveSupporting(skillDir, filePath string) (string, string) {
	if err := validateSkillFilePath(filePath); err != "" {
		return "", err
	}
	target := filepath.Join(skillDir, filepath.FromSlash(filePath))
	if msg := validateWithinDir(target, skillDir); msg != "" {
		return "", msg
	}
	return target, ""
}

func opShapeError(action string, args map[string]any) string {
	switch action {
	case "create":
		if strings.TrimSpace(argString(args, "content", "")) == "" {
			return "content is required for 'create'. Provide the full SKILL.md text (frontmatter + body)."
		}
	case "edit":
		if strings.TrimSpace(argString(args, "content", "")) == "" {
			return "content is required for a full rewrite. Provide the full updated SKILL.md text."
		}
	case "write_file":
		if strings.TrimSpace(argString(args, "file_path", "")) == "" {
			return "file_path is required for 'write_file'. Example: 'references/api-guide.md'"
		}
		if _, ok := args["file_content"]; !ok || args["file_content"] == nil {
			return "file_content is required for 'write_file'."
		}
	case "remove_file":
		if strings.TrimSpace(argString(args, "file_path", "")) == "" {
			return "file_path is required for 'remove_file'."
		}
	case "patch":
		content := argString(args, "content", "")
		oldS := argString(args, "old_string", "")
		_, hasNew := args["new_string"]
		if content != "" && (oldS != "" || hasNew) {
			return patchEitherOr
		}
		if oldS == "" && content == "" {
			return patchNeedsOldString
		}
		if content == "" && !hasNew {
			return patchNeedsNewString
		}
	}
	return ""
}

// SkillManage mutates skills under official writable roots: local $HERMES_HOME/skills
// or skills.create_dir for creates, and local/create_dir/external_dirs for edits.
// Trusted project skills are not writable through this tool (official find omits them).
// Plugin/hub install sources stay not-implemented.
func SkillManage(args map[string]any, env Env) string {
	if ops, ok := asOpList(args["operations"]); ok && args["operations"] != nil {
		return skillManageBatch(ops, argString(args, "name", ""), env)
	}
	action := strings.TrimSpace(argString(args, "action", ""))
	if action == "" {
		return skillShapeErr("operations must be a non-empty array.")
	}
	return skillManageOne(action, args, env)
}

func skillManageBatch(ops []map[string]any, defaultName string, env Env) string {
	if len(ops) == 0 {
		return skillShapeErr("operations must be a non-empty array.")
	}
	if len(ops) > skillBatchMaxOps {
		return skillShapeErr("operations is capped at " + commaInt(skillBatchMaxOps) + " ops per call.")
	}
	hasDelete := false
	for _, op := range ops {
		if strings.TrimSpace(argString(op, "action", "")) == "delete" {
			hasDelete = true
			break
		}
	}
	if hasDelete {
		if len(ops) != 1 {
			return skillShapeErr("delete must be the SOLE op in its call — it doesn't compose with other ops' rollback.")
		}
		nm := strings.TrimSpace(argString(ops[0], "name", defaultName))
		if nm == "" {
			return skillShapeErr("operations[0] (delete) needs a 'name'.")
		}
		return skillManageOne("delete", ops[0], env)
	}
	names := make([]string, len(ops))
	for i, op := range ops {
		act := strings.TrimSpace(argString(op, "action", ""))
		if act == "" {
			return skillShapeErr("operations[" + commaInt(i) + "] needs an 'action'.")
		}
		if act != "create" && act != "patch" && act != "write_file" && act != "remove_file" {
			return skillShapeErr("operations[" + commaInt(i) + "]: unknown action '" + act +
				"'. Batchable: create, patch, remove_file, write_file; delete must be sole.")
		}
		nm := strings.TrimSpace(argString(op, "name", defaultName))
		if nm == "" {
			return skillShapeErr("operations[" + commaInt(i) + "] needs a 'name' (the skill it targets).")
		}
		if err := opShapeError(act, op); err != "" {
			return skillShapeErr("operations[" + commaInt(i) + "] (" + act + " on '" + nm + "'): " + err)
		}
		if act == "create" {
			if err := validateSkillCategory(argString(op, "category", "")); err != "" {
				return skillShapeErr("operations[" + commaInt(i) + "] (" + act + " on '" + nm + "'): " + err)
			}
		}
		names[i] = nm
		if act == "create" {
			for j := 0; j < i; j++ {
				if names[j] == nm {
					return skillShapeErr("operations[" + commaInt(i) + "]: create for '" + nm + "' must precede that skill's other ops.")
				}
			}
		}
	}
	var results []any
	// Snapshot existing skills then apply; roll back on first failure.
	type touch struct {
		name, dir, snap string
		created         bool
	}
	var touched []touch
	saveSnap := func(name, dir string, isNew bool) error {
		for _, t := range touched {
			if t.name == name {
				return nil
			}
		}
		if isNew {
			touched = append(touched, touch{name: name, dir: dir, created: true})
			return nil
		}
		tmp, err := os.MkdirTemp("", "skill-snap-*")
		if err != nil {
			return err
		}
		dest := filepath.Join(tmp, filepath.Base(dir))
		if err := copyDir(dir, dest); err != nil {
			os.RemoveAll(tmp)
			return err
		}
		touched = append(touched, touch{name: name, dir: dir, snap: dest})
		return nil
	}
	restoreAll := func() {
		for i := len(touched) - 1; i >= 0; i-- {
			t := touched[i]
			if t.created {
				_ = os.RemoveAll(t.dir)
				continue
			}
			if t.snap != "" && dirExists(t.snap) {
				_ = os.RemoveAll(t.dir)
				_ = copyDir(t.snap, t.dir)
			}
		}
		for _, t := range touched {
			if t.snap != "" {
				_ = os.RemoveAll(filepath.Dir(t.snap))
			}
		}
	}
	for i, op := range ops {
		act := strings.TrimSpace(argString(op, "action", ""))
		nm := names[i]
		loc := findSkill(env, nm)
		if loc != nil {
			if err := saveSnap(nm, loc.Dir, false); err != nil {
				restoreAll()
				return skillManageErr("Failed to snapshot skill '"+nm+"' for atomic rollback.", nil)
			}
		} else if act == "create" {
			// remember the would-be dir after a successful create
		}
		raw := skillManageOne(act, op, env)
		parsed := map[string]any{}
		if err := jsonUnmarshalLoose(raw, &parsed); err != nil || parsed["success"] != true {
			restoreAll()
			if err == nil {
				msg, _ := parsed["error"].(string)
				if msg == "" {
					msg = raw
				}
				return skillManageErr("operations["+commaInt(i)+"] ("+act+" on '"+nm+"') failed: "+msg, nil)
			}
			return raw
		}
		if act == "create" {
			if loc := findSkill(env, nm); loc != nil {
				_ = saveSnap(nm, loc.Dir, true)
			}
		}
		entry := map[string]any{"name": nm, "action": act, "success": true}
		if fp := argString(op, "file_path", ""); fp != "" {
			entry["file_path"] = fp
		}
		results = append(results, entry)
	}
	for _, t := range touched {
		if t.snap != "" {
			_ = os.RemoveAll(filepath.Dir(t.snap))
		}
	}
	return officialJSON(map[string]any{
		"success":            true,
		"operations_applied": len(results),
		"results":            results,
	})
}

func jsonUnmarshalLoose(s string, dest *map[string]any) error {
	return json.Unmarshal([]byte(s), dest)
}

func skillManageOne(action string, args map[string]any, env Env) string {
	name := strings.TrimSpace(argString(args, "name", ""))
	if strings.Contains(name, ":") {
		return skillManageErr("Plugin-qualified skill names (plugin:skill) are not implemented yet in hermes-agent-go.", nil)
	}
	if err := opShapeError(action, args); err != "" {
		return skillShapeErr(err)
	}
	checkName := name
	if action != "create" && name != "" {
		checkName = filepath.Base(name)
	}
	if err := validateSkillName(checkName); err != "" {
		return skillManageErr(err, nil)
	}
	switch action {
	case "create":
		return createSkill(name, argString(args, "content", ""), argString(args, "category", ""), env)
	case "edit":
		return editSkill(name, argString(args, "content", ""), env)
	case "patch":
		if c := argString(args, "content", ""); c != "" {
			return editSkill(name, c, env)
		}
		_, hasNew := args["new_string"]
		var newPtr *string
		if hasNew {
			s := argString(args, "new_string", "")
			newPtr = &s
		}
		return patchSkill(name, argString(args, "old_string", ""), newPtr, argString(args, "file_path", ""), argBool(args, "replace_all", false), env)
	case "delete":
		return deleteSkill(name, argString(args, "absorbed_into", ""), env)
	case "write_file":
		return writeSkillFile(name, argString(args, "file_path", ""), argString(args, "file_content", ""), env)
	case "remove_file":
		return removeSkillFile(name, argString(args, "file_path", ""), env)
	default:
		return skillManageErr("Unknown action '"+action+"'. Use: create, edit, patch, delete, write_file, remove_file", nil)
	}
}

func createSkill(name, content, category string, env Env) string {
	if err := validateSkillCategory(category); err != "" {
		return skillManageErr(err, nil)
	}
	if err := validateFrontmatter(content); err != "" {
		return skillManageErr(err, nil)
	}
	if err := validateContentSize(content, "SKILL.md"); err != "" {
		return skillManageErr(err, nil)
	}
	if err := descriptionBudgetError(content, "", false); err != "" {
		return skillManageErr(err, nil)
	}
	if existing := findSkill(env, name); existing != nil {
		return skillManageErr("A skill named '"+name+"' already exists at "+existing.Dir+".", nil)
	}
	root := skills.CreateBase(scanOptsFromEnv(env))
	if root == "" {
		return skillManageErr("Hermes home is not set; cannot create a skill.", nil)
	}
	skillDir := resolveNewSkillDir(env, name, category)
	// create_dir may not exist yet; lexical UnderRoot is the fence until mkdir.
	if !skills.UnderRoot(skillDir, root) {
		return skillManageErr("Path escapes allowed directory: "+skillDir+" is not inside "+root, nil)
	}
	if dirExists(root) {
		if msg := validateWithinDir(skillDir, root); msg != "" && !strings.Contains(msg, "is not inside") {
			// A dangling symlink at the target is still an escape; a missing path is OK.
			if st, err := os.Lstat(skillDir); err == nil && st.Mode()&os.ModeSymlink != 0 {
				return skillManageErr(msg, nil)
			}
		}
	}
	if err := os.MkdirAll(filepath.Dir(skillDir), 0o755); err != nil {
		return skillManageErr("Failed to create skill directory.", nil)
	}
	if err := os.Mkdir(skillDir, 0o755); err != nil {
		if os.IsExist(err) {
			entries, rerr := os.ReadDir(skillDir)
			usable := rerr == nil && len(entries) == 0
			if st, lerr := os.Lstat(skillDir); lerr == nil && st.Mode()&os.ModeSymlink != 0 {
				usable = false
			}
			if !usable {
				return skillManageErr("Cannot create skill '"+name+"': "+skillDir+" already exists (not an empty "+
					"directory, or unreadable). Choose another name, or move/remove that path and retry.", nil)
			}
		} else {
			return skillManageErr("Failed to create skill directory.", nil)
		}
	}
	md := filepath.Join(skillDir, "SKILL.md")
	if err := os.WriteFile(md, []byte(content), 0o644); err != nil {
		_ = os.Remove(md)
		_ = os.Remove(skillDir)
		return skillManageErr("Failed to write SKILL.md.", nil)
	}
	display := name
	if strings.TrimSpace(category) != "" {
		display = filepath.ToSlash(filepath.Join(category, name))
	}
	out := map[string]any{
		"success":  true,
		"message":  "Skill '" + name + "' created.",
		"path":     display,
		"skill_md": md,
		"hint": "To add reference files, templates, or scripts, use " +
			"skill_manage(action='write_file', name='" + name + "', file_path='references/example.md', " +
			"file_content='...')",
	}
	if strings.TrimSpace(category) != "" {
		out["category"] = category
	}
	return officialJSON(out)
}

func editSkill(name, content string, env Env) string {
	if err := validateFrontmatter(content); err != "" {
		return skillManageErr(err, nil)
	}
	if err := validateContentSize(content, "SKILL.md"); err != "" {
		return skillManageErr(err, nil)
	}
	loc := findSkill(env, name)
	if loc == nil {
		return skillManageErr(skillNotFoundError(env, name, ""), nil)
	}
	before, _ := os.ReadFile(loc.MD)
	if err := descriptionBudgetError(content, string(before), true); err != "" {
		return skillManageErr(err, nil)
	}
	if err := os.WriteFile(loc.MD, []byte(content), 0o644); err != nil {
		return skillManageErr("Failed to write SKILL.md.", nil)
	}
	return officialJSON(map[string]any{
		"success": true,
		"message": "Skill '" + name + "' updated (full rewrite).",
		"path":    loc.Dir,
	})
}

func patchSkill(name, oldString string, newString *string, filePath string, replaceAll bool, env Env) string {
	if oldString == "" {
		return skillManageErr(patchNeedsOldString, nil)
	}
	if newString == nil {
		return skillManageErr(patchNeedsNewString, nil)
	}
	loc := findSkill(env, name)
	if loc == nil {
		return skillManageErr(skillNotFoundError(env, name, ""), nil)
	}
	targetLabel := filePath
	if targetLabel == "" {
		targetLabel = "SKILL.md"
	}
	var target string
	if filePath != "" {
		t, err := resolveSupporting(loc.Dir, filePath)
		if err != "" {
			return skillManageErr(err, nil)
		}
		target = t
	} else {
		target = loc.MD
	}
	if !fileExists(target) {
		rel, _ := filepath.Rel(loc.Dir, target)
		return skillManageErr("File not found: "+filepath.ToSlash(rel), nil)
	}
	b, err := os.ReadFile(target)
	if err != nil {
		return skillManageErr("Failed to read "+targetLabel+".", nil)
	}
	content := strings.TrimPrefix(string(b), "\ufeff")
	res, notes := fuzzyFindAndReplaceNotes(content, oldString, *newString, replaceAll)
	if res.Error != "" {
		hint := formatNoMatchHint(res.Error, res.Count, oldString, content)
		clip := content
		if len(clip) > 500 {
			clip = clip[:500] + "..."
		}
		return skillManageErr(res.Error+hint, map[string]any{"file_preview": clip})
	}
	if err := validateContentSize(res.Content, targetLabel); err != "" {
		return skillManageErr(err, nil)
	}
	if filePath == "" {
		if err := validateFrontmatter(res.Content); err != "" {
			return skillManageErr("Patch would break SKILL.md structure: "+err, nil)
		}
		if err := descriptionBudgetError(res.Content, content, true); err != "" {
			return skillManageErr(err, nil)
		}
	}
	if err := os.WriteFile(target, []byte(res.Content), 0o644); err != nil {
		return skillManageErr("Failed to write "+targetLabel+".", nil)
	}
	noun := "replacement"
	if res.Count > 1 {
		noun = "replacements"
	}
	out := map[string]any{
		"success": true,
		"message": "Patched " + targetLabel + " in skill '" + name + "' (" + commaInt(res.Count) + " " + noun + ").",
	}
	if len(notes) > 0 {
		out["note"] = strings.Join(notes, "\n")
	}
	return officialJSON(out)
}

func deleteSkill(name, absorbedInto string, env Env) string {
	if essentialSkills[filepath.Base(name)] {
		return skillManageErr("Skill '"+filepath.Base(name)+"' is essential to Hermes (the agent's own "+
			"operating manual referenced by the system prompt) and "+
			"cannot be deleted. Patches and edits are still allowed.", nil)
	}
	loc := findSkill(env, name)
	if loc == nil {
		return skillManageErr(skillNotFoundError(env, name, ""), nil)
	}
	root := skillsDir(env)
	if unsafe := validateDeleteTarget(loc.Dir, root); unsafe != "" {
		return skillManageErr(unsafe, nil)
	}
	absorbedNote := ""
	absorbed := strings.TrimSpace(absorbedInto)
	if absorbed != "" {
		if absorbed == name || absorbed == filepath.Base(name) {
			return skillManageErr("absorbed_into='"+absorbed+"' cannot equal the skill being deleted.", nil)
		}
		if findSkill(env, absorbed) == nil {
			return skillManageErr("absorbed_into='"+absorbed+"' does not exist. "+
				"Create or patch the umbrella skill first, then retry the delete.", nil)
		}
		absorbedNote = " Content absorbed into '" + absorbed + "'."
	}
	if err := os.RemoveAll(loc.Dir); err != nil {
		return skillManageErr("Failed to delete skill '"+name+"'.", nil)
	}
	parent := filepath.Dir(loc.Dir)
	if parent != root {
		if entries, err := os.ReadDir(parent); err == nil && len(entries) == 0 {
			_ = os.Remove(parent)
		}
	}
	return officialJSON(map[string]any{
		"success": true,
		"message": "Skill '" + name + "' deleted." + absorbedNote,
	})
}

func validateDeleteTarget(skillDir, root string) string {
	st, err := os.Lstat(skillDir)
	if err != nil {
		return "Refusing to delete '" + skillDir + "': could not resolve path (" + err.Error() + ")."
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return "Refusing to delete '" + skillDir + "': the skill directory is a " +
			"symlink/junction. Remove the link target manually if intended."
	}
	resolved, err := filepath.EvalSymlinks(skillDir)
	if err != nil {
		return "Refusing to delete '" + skillDir + "': could not resolve path (" + err.Error() + ")."
	}
	absRoot, _ := filepath.Abs(root)
	if r, err := filepath.EvalSymlinks(absRoot); err == nil {
		absRoot = r
	}
	if resolved == absRoot {
		return "Refusing to delete '" + skillDir + "': resolves to the skills root " +
			"itself, which would remove every installed skill."
	}
	rel, err := filepath.Rel(absRoot, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "..") {
		return "Refusing to delete '" + skillDir + "': path does not resolve inside any known skills root."
	}
	return ""
}

func writeSkillFile(name, filePath, fileContent string, env Env) string {
	if err := validateSkillFilePath(filePath); err != "" {
		return skillManageErr(err, nil)
	}
	if len([]byte(fileContent)) > maxSkillFileBytes {
		return skillManageErr("File content is "+commaInt(len([]byte(fileContent)))+" bytes (limit: "+
			commaInt(maxSkillFileBytes)+" bytes / 1 MiB). Consider splitting into smaller files.", nil)
	}
	if err := validateContentSize(fileContent, filePath); err != "" {
		return skillManageErr(err, nil)
	}
	loc := findSkill(env, name)
	if loc == nil {
		return skillManageErr(skillNotFoundError(env, name, " Create it first with action='create'."), nil)
	}
	target, errMsg := resolveSupporting(loc.Dir, filePath)
	if errMsg != "" {
		return skillManageErr(errMsg, nil)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return skillManageErr("Failed to write '"+filePath+"'.", nil)
	}
	if err := os.WriteFile(target, []byte(fileContent), 0o644); err != nil {
		return skillManageErr("Failed to write '"+filePath+"'.", nil)
	}
	return officialJSON(map[string]any{
		"success": true,
		"message": "File '" + filePath + "' written to skill '" + name + "'.",
		"path":    target,
	})
}

func removeSkillFile(name, filePath string, env Env) string {
	if err := validateSkillFilePath(filePath); err != "" {
		return skillManageErr(err, nil)
	}
	loc := findSkill(env, name)
	if loc == nil {
		return skillManageErr(skillNotFoundError(env, name, ""), nil)
	}
	target, errMsg := resolveSupporting(loc.Dir, filePath)
	if errMsg != "" {
		return skillManageErr(errMsg, nil)
	}
	if !fileExists(target) {
		var available []string
		for sub := range skillAllowedSubdirs {
			base := filepath.Join(loc.Dir, sub)
			_ = filepath.Walk(base, func(p string, info os.FileInfo, err error) error {
				if err != nil || info == nil || !info.Mode().IsRegular() {
					return nil
				}
				rel, _ := filepath.Rel(loc.Dir, p)
				available = append(available, filepath.ToSlash(rel))
				return nil
			})
		}
		extra := map[string]any{}
		if len(available) > 0 {
			extra["available_files"] = available
		}
		return skillManageErr("File '"+filePath+"' not found in skill '"+name+"'.", extra)
	}
	if err := os.Remove(target); err != nil {
		return skillManageErr("Failed to remove '"+filePath+"'.", nil)
	}
	return officialJSON(map[string]any{
		"success": true,
		"message": "File '" + filePath + "' removed from skill '" + name + "'.",
	})
}

func copyDir(src, dest string) error {
	return filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		t := filepath.Join(dest, rel)
		if info.IsDir() {
			return os.MkdirAll(t, info.Mode())
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil // do not copy symlinks out of the skill tree
		}
		if err := os.MkdirAll(filepath.Dir(t), 0o755); err != nil {
			return err
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(t, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode())
		if err != nil {
			return err
		}
		_, err = io.Copy(out, in)
		cerr := out.Close()
		if err != nil {
			return err
		}
		return cerr
	})
}
