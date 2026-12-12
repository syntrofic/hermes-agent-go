package tuigateway

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/curator"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
	"github.com/syntrofic/hermes-agent-go/internal/slash"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

type dispatchSkill struct {
	Success       bool
	Name, Content string
	Dir           string              `json:"skill_dir"`
	Linked        map[string][]string `json:"linked_files"`
}

func (v dispatchSkill) block(note, instruction, profile string) string {
	lines := []string{note, "", strings.TrimSpace(v.Content)}
	if v.Dir != "" {
		lines = append(lines, "", "[Skill directory: "+v.Dir+"]", "Resolve any relative paths in this skill (e.g. `scripts/foo.js`, `templates/config.yaml`) against that directory, then run them with the terminal tool using the absolute path.")
		var files []string
		for _, items := range v.Linked {
			files = append(files, items...)
		}
		if len(files) > 0 {
			slices.Sort(files)
			lines = append(lines, "", "[This skill has supporting files (paths relative to the skill directory above):]")
			for _, file := range files {
				lines = append(lines, "- "+file)
			}
			target, err := filepath.Rel(filepath.Join(profile, "skills"), v.Dir)
			if err != nil || !filepath.IsLocal(target) {
				target = v.Name
			}
			lines = append(lines, fmt.Sprintf("\nLoad any of these with skill_view(name=\"%s\", file_path=\"<path>\"), or run scripts directly by absolute path (e.g. `node %s/scripts/foo.js`).", target, v.Dir))
		}
	}
	if instruction != "" {
		lines = append(lines, "", "The user has provided the following instruction alongside the skill invocation: "+instruction)
	}
	if profile == home.Dir() {
		curator.BumpUse(v.Name)
	}
	return strings.Join(lines, "\n")
}

func dispatchSkills(id any, s liveSession, name, arg string, viaSlash bool) any {
	opts := skills.DefaultScanOpts()
	opts.HermesHome, opts.Cwd, opts.SessionPlatform = s.ProfileHome, s.CWD, s.Source
	bundle := slash.FindBundle(s.ProfileHome, name)
	bySlug := map[string]string{}
	for _, e := range skills.CommandEntries(opts) {
		key := skillCommandSlug(e.LoadName)
		if key != "" && slash.Resolve(key) == nil && bySlug[key] == "" {
			bySlug[key] = e.LoadName
		}
	}
	key := strings.ToLower(name)
	if bundle == nil && bySlug[key] == "" {
		return nil
	}
	if bundle == nil && viaSlash {
		return Err(id, 4018, "skill command: use command.dispatch for /"+name)
	}
	instruction := strings.TrimSpace(arg)
	ids := []string{bySlug[key]}
	typed := []string{"/" + key}
	if bundle != nil {
		ids = bundle.Skills
	} else {
		for len(ids) < 5 && strings.HasPrefix(instruction, "/") {
			token := strings.Fields(instruction)[0]
			next := bySlug[strings.ToLower(strings.TrimPrefix(token, "/"))]
			if next == "" || slices.Contains(ids, next) {
				break
			}
			ids = append(ids, next)
			typed = append(typed, token)
			instruction = strings.TrimSpace(strings.TrimPrefix(instruction, token))
		}
	}
	var loaded, missing, blocks []string
	var first string
	env := tools.Env{Cwd: s.CWD, Home: os.Getenv("HOME"), HermesHome: s.ProfileHome, TaskID: s.SessionKey}
	seen := map[string]bool{}
	for _, identifier := range ids {
		if seen[identifier] {
			continue
		}
		seen[identifier] = true
		var v dispatchSkill
		raw := tools.SkillView(map[string]any{"name": identifier}, env)
		if err := json.Unmarshal([]byte(raw), &v); err != nil || !v.Success {
			missing = append(missing, identifier)
			continue
		}
		if first == "" {
			first = v.Name
		}
		loaded = append(loaded, v.Name)
		if bundle == nil && len(ids) == 1 {
			note := fmt.Sprintf("[IMPORTANT: The user has invoked the \"%s\" skill, indicating they want you to follow its instructions. The full skill content is loaded below.]", v.Name)
			return OK(id, map[string]any{"type": "skill", "message": v.block(note, instruction, s.ProfileHome), "name": v.Name, "display": strings.TrimSpace("/" + v.Name + " " + instruction)})
		}
		note := fmt.Sprintf("[Loaded as part of the stacked skill invocation \"%s\".]", v.Name)
		if bundle != nil {
			note = fmt.Sprintf("[Loaded as part of the \"%s\" skill bundle.]", bundle.Name)
		}
		blocks = append(blocks, v.block(note, "", s.ProfileHome))
	}
	if len(blocks) == 0 {
		if bundle != nil {
			return Err(id, 4018, "failed to load bundle: /"+bundle.Slug)
		}
		return nil
	}
	label := strings.Join(typed, " ")
	subject := "\"" + label + "\" stacked skill bundle"
	notice := fmt.Sprintf("⚡ Loading %d stacked skills: %s", len(loaded), strings.Join(loaded, ", "))
	result := map[string]any{"type": "skill"}
	if bundle != nil {
		label = "/" + bundle.Name
		subject = "\"" + bundle.Name + "\" skill bundle"
		notice = fmt.Sprintf("⚡ Loading bundle: %s (%d skills)", bundle.Name, len(loaded))
		result["type"] = "send"
	} else {
		result["name"] = first
	}
	header := []string{fmt.Sprintf("[IMPORTANT: The user has invoked the %s, loading %d skills together. Treat every skill below as active guidance for this turn.]", subject, len(loaded)), ""}
	if bundle != nil {
		header = append(header, "Bundle: "+bundle.Name)
	}
	header = append(header, "Skills loaded: "+strings.Join(loaded, ", "))
	if len(missing) > 0 {
		header = append(header, "Skills missing (skipped): "+strings.Join(missing, ", "))
		notice += "\nSkipped missing skills: " + strings.Join(missing, ", ")
	}
	if bundle != nil && bundle.Instruction != "" {
		header = append(header, "", "Bundle instruction: "+bundle.Instruction)
	}
	if instruction != "" {
		header = append(header, "", "User instruction: "+instruction)
	}
	result["message"] = strings.Join(header, "\n") + "\n\n" + strings.Join(blocks, "\n\n")
	result["notice"], result["display"] = notice, strings.TrimSpace(label+" "+instruction)
	return OK(id, result)
}
