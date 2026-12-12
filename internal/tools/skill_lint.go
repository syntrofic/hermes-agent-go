package tools

import (
	"fmt"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Keep the diagnostics advisory and static. No skill scripts are executed.
type skillLintFinding struct {
	Severity string `json:"severity"`
	Rule     string `json:"rule"`
	Message  string `json:"message"`
}

var skillLintName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
var skillLintFences = regexp.MustCompile("(?s)```.*?```")
var skillLintSection = regexp.MustCompile(`(?m)^#+\s+When to [Uu]se`)
var skillLintIncident = regexp.MustCompile(`(^|[^\pL\pN_/])#[0-9]{3,6}\b|\b(PR|issue)\s*#?[0-9]{3,6}\b`)
var skillLintReference = regexp.MustCompile(`(references|templates|assets)/[\pL\pN_./-]+`)

func skillLint(content, dir string, limit int) []skillLintFinding {
	findings := []skillLintFinding{}
	warn := func(rule, message string) { findings = append(findings, skillLintFinding{"warning", rule, message}) }
	fail := func(rule, message string) { findings = append(findings, skillLintFinding{"error", rule, message}) }
	fm, body := skills.ParseFrontmatter(content)
	name, _ := fm["name"].(string)
	name = strings.TrimSpace(name)
	if name != "" && !skillLintName.MatchString(name) {
		fail("name-format", fmt.Sprintf("name '%s' must be lowercase letters, digits, hyphens, and underscores only.", name))
	}
	if name != "" && dir != "" && name != filepath.Base(dir) {
		fail("name-dir-mismatch", fmt.Sprintf("frontmatter name '%s' does not match directory '%s'; they must be identical.", name, filepath.Base(dir)))
	}
	desc := descriptionOf(content)
	if n := utf8.RuneCountInString(desc); n > limit {
		warn("description-length", fmt.Sprintf("description is %d chars; the skill index shows %d and clips the rest, losing routing signal. Keep it to one sentence.", n, limit))
	}
	var hits []any
	for _, word := range []string{"powerful", "comprehensive", "seamless", "advanced", "cutting-edge", "state-of-the-art", "revolutionary", "robust"} {
		if regexp.MustCompile(`\b` + word + `\b`).MatchString(strings.ToLower(desc)) {
			hits = append(hits, word)
		}
	}
	if len(hits) > 0 {
		warn("description-marketing", "description contains marketing words "+pyval.Repr(hits)+"; state the capability, not adjectives.")
	}
	for _, k := range []string{"version", "author", "license"} {
		if _, ok := fm[k]; !ok {
			warn("missing-metadata", fmt.Sprintf("frontmatter is missing '%s'; every peer skill has it.", k))
		}
	}
	meta, _ := fm["metadata"].(map[string]any)
	hermes, _ := meta["hermes"].(map[string]any)
	if hermes == nil {
		warn("missing-metadata", "frontmatter is missing metadata.hermes.{tags, related_skills}.")
	} else if _, ok := hermes["tags"]; !ok {
		warn("missing-metadata", "metadata.hermes.tags is missing.")
	}
	author, _ := fm["author"].(string)
	switch strings.ToLower(strings.TrimSpace(author)) {
	case "hermes", "agent", "hermes agent":
		if author != "Hermes Agent" {
			warn("author-caps", fmt.Sprintf("author '%s' should be 'Hermes Agent' (proper caps) or a real contributor name.", author))
		}
	}
	platforms, ok := fm["platforms"].([]any)
	if !ok && fm["platforms"] != nil && fm["platforms"] != "" {
		platforms = []any{fm["platforms"]}
	}
	var bad []any
	for _, v := range platforms {
		switch strings.ToLower(fmt.Sprint(v)) {
		case "linux", "macos", "windows", "darwin":
		default:
			bad = append(bad, v)
		}
	}
	if len(bad) > 0 {
		warn("platforms-value", "platforms contains unrecognized value(s) "+pyval.Repr(bad)+"; expected a subset of ['darwin', 'linux', 'macos', 'windows'].")
	}
	if n := utf8.RuneCountInString(body); n > 24000 {
		warn("oversized-body", "SKILL.md body is "+commaInt(n)+" chars (~"+commaInt(n/4)+" tokens); skill_view loads all of it and it stays in context for every later call of the session. Keep the always-on rules here (~200 lines) and move topic depth into references/<topic>.md, linked from the body.")
	}
	prose := skillLintFences.ReplaceAllString(body, "")
	for _, pair := range [][2]string{{"grep", "search_files"}, {"rg", "search_files"}, {"cat", "read_file"}, {"head", "read_file"}, {"tail", "read_file"}, {"sed", "patch"}, {"awk", "patch"}, {"find", "search_files (target='files')"}, {"ls", "search_files (target='files')"}} {
		if strings.Contains(prose, "`"+pair[0]+"`") {
			warn("shell-utility-reference", fmt.Sprintf("prose references `%s`; name the native tool `%s` instead.", pair[0], pair[1]))
		}
	}
	if !skillLintSection.MatchString(body) {
		warn("missing-section", "no '## When to Use' section found; skills need explicit trigger conditions near the top.")
	}
	if refs := len(skillLintIncident.FindAllString(prose, -1)); refs >= 4 && refs*2000 >= utf8.RuneCountInString(prose) {
		warn("incident-log-shape", fmt.Sprintf("%d PR/issue references in prose; write the generalizable rule + why and drop the incident numbers — the rule must stand without the story.", refs))
	}
	if dir == "" {
		return findings
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return findings
	}
	defer root.Close()
	seen := map[string]bool{}
	for _, rel := range skillLintReference.FindAllString(body, -1) {
		if seen[rel] || strings.HasSuffix(rel, "/") {
			continue
		}
		seen[rel] = true
		if _, err := root.Stat(rel); err != nil {
			warn("dangling-reference", fmt.Sprintf("body references '%s' but that file does not exist in the skill directory.", rel))
		}
	}
	if len(platforms) == 0 {
		offenders := []string{}
		_ = fs.WalkDir(root.FS(), "scripts", func(p string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return nil
			}
			switch filepath.Ext(p) {
			case ".py", ".sh", ".bash":
			default:
				return nil
			}
			f, e := root.Open(p)
			if e != nil {
				return nil
			}
			defer f.Close()
			raw, e := io.ReadAll(io.LimitReader(f, 1<<20))
			if e != nil {
				return nil
			}
			var found []any
			for _, term := range []string{"fcntl", "termios", "os.setsid", "signal.SIGKILL", "osascript", "/proc/", "apt-get", "systemctl"} {
				if strings.Contains(string(raw), term) {
					found = append(found, term)
				}
			}
			if len(found) > 0 {
				offenders = append(offenders, d.Name()+": "+pyval.Repr(found))
			}
			return nil
		})
		if len(offenders) > 0 {
			warn("platforms-gating", "scripts use POSIX-only primitives ("+strings.Join(offenders, "; ")+") but no 'platforms:' frontmatter is declared. Fix cross-platform or gate with platforms: [linux, macos].")
		}
	}
	for _, name := range []string{"README.md", "CHANGELOG.md", "install.sh", ".env", ".env.example", ".gitignore"} {
		if _, e := root.Stat(name); e == nil {
			warn("forbidden-file", fmt.Sprintf("skill ships '%s'; skills should not include scaffolding/config files.", name))
		}
	}
	n := 0
	_ = fs.WalkDir(root.FS(), "references", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if strings.HasPrefix(d.Name(), "_") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() && strings.HasSuffix(d.Name(), ".md") {
			n++
		}
		return nil
	})
	if n > 60 {
		warn("references-sprawl", fmt.Sprintf("%d files under references/; that is a per-session log, not topical depth. Merge same-topic files into one rule set and drop incident narration.", n))
	}
	return findings
}
func attachSkillLint(out map[string]any, content, dir string, before *string, env Env) {
	limit := skillDescriptionLimit(env)
	old := map[string]bool{}
	if before != nil {
		for _, issue := range skillLint(*before, dir, limit) {
			old[issue.Rule] = true
		}
	}
	var added []skillLintFinding
	for _, issue := range skillLint(content, dir, limit) {
		if !old[issue.Rule] {
			added = append(added, issue)
		}
	}
	if len(added) > 0 {
		out["lint_warnings"] = added
		out["lint_hint"] = "The write succeeded. These are advisory authoring-convention findings (not blockers) — fix them with skill_manage(action='patch') to match Hermes skill standards."
	}
}
