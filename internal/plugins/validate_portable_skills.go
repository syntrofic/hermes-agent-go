package plugins

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

var skillNameRE = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

func parsePortableSkillFrontmatter(content string) (map[string]any, error) {
	content = strings.TrimPrefix(content, "\ufeff")
	if !strings.HasPrefix(content, "---") {
		return nil, fmt.Errorf("missing YAML frontmatter")
	}
	rest := content[3:]
	loc := regexp.MustCompile(`\n---\s*\n`).FindStringIndex(rest)
	if loc == nil {
		return nil, fmt.Errorf("unterminated YAML frontmatter")
	}
	var parsed any
	if err := yaml.Unmarshal([]byte(rest[:loc[0]]), &parsed); err != nil {
		return nil, fmt.Errorf("invalid YAML frontmatter: %v", err)
	}
	m, ok := parsed.(map[string]any)
	if !ok {
		// yaml.v3 may use map[string]interface{} already; also handle map[any]any
		if am, ok := parsed.(map[string]interface{}); ok {
			m = am
		} else {
			return nil, fmt.Errorf("YAML frontmatter must be an object")
		}
	}
	return m, nil
}

func validSkillFrontmatter(front map[string]any, directoryName string) string {
	name, _ := front["name"].(string)
	if name != directoryName || len(name) < 1 || len(name) > 64 || !skillNameRE.MatchString(name) || strings.Contains(name, "--") {
		return "name must match the directory and satisfy Agent Skills constraints"
	}
	desc, ok := front["description"].(string)
	if !ok || len(desc) < 1 || len(desc) > 1024 {
		return "description must be a non-empty string of at most 1024 characters"
	}
	if _, has := front["license"]; has {
		if _, ok := front["license"].(string); !ok {
			return "license must be a string"
		}
	}
	if _, has := front["compatibility"]; has {
		c, ok := front["compatibility"].(string)
		if !ok || len(c) < 1 || len(c) > 500 {
			return "compatibility must be a string of 1 to 500 characters"
		}
	}
	if meta, has := front["metadata"]; has {
		mm, ok := meta.(map[string]any)
		if !ok {
			return "metadata must map string keys to string values"
		}
		for k, v := range mm {
			if _, ok := v.(string); !ok || k == "" {
				return "metadata must map string keys to string values"
			}
		}
	}
	if _, has := front["allowed-tools"]; has {
		if _, ok := front["allowed-tools"].(string); !ok {
			return "allowed-tools must be a string"
		}
	}
	return ""
}

// discoverPortableSkillDiagnostics is official _discover_skills diagnostics only
// (read-only; no resolve() that requires the path to exist beyond Lstat; no writes).
func discoverPortableSkillDiagnostics(pluginDir string) []string {
	skillsRoot := filepath.Join(pluginDir, "skills")
	st, err := os.Lstat(skillsRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return nil
	}
	if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() || !underDir(pluginDir, skillsRoot) {
		return []string{"skills: skills must be an in-root directory"}
	}
	entries, err := os.ReadDir(skillsRoot)
	if err != nil {
		return []string{fmt.Sprintf("skills: cannot list skills: %v", err)}
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	var diags []string
	for _, name := range names {
		child := filepath.Join(skillsRoot, name)
		cst, err := os.Lstat(child)
		if err != nil || !cst.IsDir() || cst.Mode()&os.ModeSymlink != 0 {
			continue
		}
		skillMD := filepath.Join(child, "SKILL.md")
		mst, err := os.Lstat(skillMD)
		if err != nil {
			continue
		}
		var errMsg string
		if mst.Mode()&os.ModeSymlink != 0 || !mst.Mode().IsRegular() || !underDir(pluginDir, skillMD) {
			errMsg = "SKILL.md must be a regular in-root file"
		} else {
			data, err := os.ReadFile(skillMD)
			if err != nil {
				errMsg = fmt.Sprintf("invalid SKILL.md: %v", err)
			} else {
				front, err := parsePortableSkillFrontmatter(string(data))
				if err != nil {
					errMsg = fmt.Sprintf("invalid SKILL.md: %v", err)
				} else {
					errMsg = validSkillFrontmatter(front, name)
				}
			}
		}
		if errMsg != "" {
			diags = append(diags, fmt.Sprintf("skill:%s: %s", name, errMsg))
		}
	}
	return diags
}

func validateStdioShape(srv map[string]any) error {
	// Official _translate_stdio field/command checks without mkdir / env expansion side effects.
	allowed := map[string]bool{"type": true, "command": true, "args": true, "env": true, "cwd": true}
	for k := range srv {
		if !allowed[k] {
			return fmt.Errorf("unknown stdio field")
		}
	}
	command, ok := srv["command"].(string)
	if !ok || command == "" || strings.ContainsRune(command, 0) {
		return fmt.Errorf("command must be a non-empty executable token")
	}
	if strings.HasPrefix(command, "./") {
		// Path expand leftover for validate admission: ./ is allowed shape-wise.
	} else if strings.ContainsAny(command, " \t\n\r") {
		return fmt.Errorf("command must contain one executable token")
	} else if strings.ContainsAny(command, `/\`) || command == "." || command == ".." {
		return fmt.Errorf("command must be a bare executable or begin with ./")
	}
	if args, has := srv["args"]; has {
		arr, ok := args.([]any)
		if !ok {
			return fmt.Errorf("args must be an array of strings")
		}
		for _, a := range arr {
			if _, ok := a.(string); !ok {
				return fmt.Errorf("args must be an array of strings")
			}
		}
	}
	if env, has := srv["env"]; has {
		m, ok := env.(map[string]any)
		if !ok {
			return fmt.Errorf("env must map string keys to string values")
		}
		for k, v := range m {
			if _, ok := v.(string); !ok {
				return fmt.Errorf("env must map string keys to string values")
			}
			ku := strings.ToUpper(k)
			if ku == "PLUGIN_ROOT" || ku == "PLUGIN_DATA" {
				return fmt.Errorf("PLUGIN_ROOT and PLUGIN_DATA are reserved")
			}
		}
	}
	if cwd, has := srv["cwd"]; has && cwd != nil {
		if _, ok := cwd.(string); !ok {
			return fmt.Errorf("cwd must be a string")
		}
	}
	return nil
}
