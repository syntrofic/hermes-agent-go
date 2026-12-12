package cli

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/rich"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
)

type skillReinstall struct {
	row            skills.CheckRow
	overwriteLocal bool
}

func skillInstallSources(c *Ctx, identifier string, update *skillReinstall) []skills.SkillSource {
	sources := skills.DefaultSources()
	if update == nil || update.row.Source == "" {
		return sources
	}
	source := update.row.Source
	if source == "skills.sh" {
		source = "skills-sh"
	}
	for _, s := range sources {
		if s.SourceID() == source {
			return []skills.SkillSource{s}
		}
	}
	hubPrintError(c.Stdout, fmt.Sprintf("no source adapter for '%s'. Refusing to resolve '%s' against other registries (that would change the skill's provenance).", source, identifier))
	return nil
}

func skillPromptLine(c *Ctx, prompt string) (string, bool) {
	fmt.Fprint(c.Stdout, prompt)
	if c.Stdin == nil {
		return "", false
	}
	r, ok := c.Stdin.(*bufio.Reader)
	if !ok {
		r = bufio.NewReader(c.Stdin)
		c.Stdin = r
	}
	line, err := r.ReadString('\n')
	return strings.TrimSpace(line), err == nil || line != ""
}

func resolveURLSkillName(c *Ctx, b *skills.SkillBundle, meta *skills.SkillMeta, override string, skip bool) bool {
	if b.Source != "url" || b.Name != "" && b.Metadata["awaiting_name"] != true {
		return true
	}
	w := c.Stdout
	switch {
	case override != "":
		if !skills.ValidURLSkillName(override) {
			hubPrint(w, fmt.Sprintf("[bold red]Invalid --name:[/] %s. Must be a lowercase identifier (letters, digits, hyphens, underscores; starts with a letter).\n", pyval.Repr(override)))
			return false
		}
		b.Name = strings.TrimSpace(override)
	case skip:
		hubPrint(w, fmt.Sprintf("[bold red]Cannot install from URL:[/] %s\n[yellow]The SKILL.md has no `name:` in its frontmatter, and the URL path doesn't produce a valid identifier.[/]\n\nRetry with an explicit name:\n  [bold]/skills install %s --name <your-name>[/]\n  [bold]hermes skills install %s --name <your-name>[/]\n\n[dim]Or ask the SKILL.md's author to add a `name:` field to its YAML frontmatter.[/]\n", b.Identifier, b.Identifier, b.Identifier))
		return false
	default:
		hubPrint(w, fmt.Sprintf("\n[yellow]The SKILL.md at %s doesn't declare a `name:` in its frontmatter,[/]\n[yellow]and the URL path doesn't produce a valid identifier either.[/]", b.Identifier))
		hubPrint(w, "[bold]Enter a skill name:[/] [dim](lowercase letters, digits, hyphens, underscores; starts with a letter)[/]")
		answer, ok := skillPromptLine(c, "Name: ")
		if !ok || !skills.ValidURLSkillName(answer) {
			if ok {
				hubPrint(w, fmt.Sprintf("[bold red]Invalid name:[/] %s. Aborting install.\n", pyval.Repr(answer)))
			}
			hubPrint(w, "[dim]Installation cancelled.[/]\n")
			return false
		}
		b.Name = answer
	}
	if b.Metadata == nil {
		b.Metadata = map[string]any{}
	}
	b.Metadata["awaiting_name"] = false
	if meta != nil {
		meta.Name = b.Name
		meta.Path = b.Name
	}
	return true
}

var skillCategoryName = regexp.MustCompile(`^[a-z][a-z0-9_/-]*$`)

func promptSkillCategory(c *Ctx) string {
	var existing []string
	entries, _ := os.ReadDir(skills.SkillsDir())
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") && !existsPath(filepath.Join(skills.SkillsDir(), e.Name(), "SKILL.md")) {
			existing = append(existing, e.Name())
		}
	}
	hubPrint(c.Stdout, "")
	if len(existing) > 0 {
		hubPrint(c.Stdout, "[bold]Pick a category[/] [dim](reuse an existing bucket, type a new one, or press Enter to install flat)[/]")
		hubPrint(c.Stdout, "[dim]Existing: "+strings.Join(existing, ", ")+"[/]")
	} else {
		hubPrint(c.Stdout, "[bold]Category[/] [dim](optional — press Enter to install flat at "+displayHermesHome()+"/skills/<name>/)[/]")
	}
	answer, ok := skillPromptLine(c, "Category: ")
	if !ok {
		return ""
	}
	if answer != "" && !skillCategoryName.MatchString(answer) {
		hubPrint(c.Stdout, "[dim]Invalid category "+pyval.Repr(answer)+" — installing flat.[/]")
		return ""
	}
	return answer
}

func confirmSkillInstall(c *Ctx, b *skills.SkillBundle, category string, src skills.SkillSource) bool {
	title := "Disclaimer"
	body := "[bold yellow]You are installing a third-party skill at your own risk.[/]\n\nExternal skills can contain instructions that influence agent behavior, shell commands, and scripts. Even after automated scanning, you should review the installed files before use.\n\n"
	if src != nil && src.SourceID() == "official" {
		if repo, _ := b.Metadata["upstream_repo"].(string); repo != "" {
			title = "Third-Party Skill"
			body = "[bold yellow]This catalog entry installs third-party content from [cyan]https://github.com/" + repo + "[/] (live default branch).[/]\n\nIt is listed in the Hermes optional-skills catalog but is not maintained by Nous Research.\n\n"
		} else {
			title = "Official Skill"
			body = "[bold bright_cyan]This is an official optional skill maintained by Nous Research.[/]\n\nIt ships with hermes-agent but is not activated by default.\nInstalling will copy it to your skills directory where the agent can use it.\n\n"
		}
	}
	body += "Files will be at: [cyan]" + displayHermesHome() + "/skills/" + filepath.ToSlash(filepath.Join(category, b.Name)) + "/[/]"
	hubPrint(c.Stdout, "")
	fmt.Fprint(c.Stdout, rich.Panel(body, title, "", rich.Width()))
	return hubConfirmOrCancel(c, "[dim]Installation cancelled.[/]\n", "[bold]Install '"+b.Name+"'?[/]")
}

func hasSkillEdits(e skills.LockEntry) bool {
	recorded := e.Str("content_hash")
	if recorded == "" {
		return false
	}
	digest, ok := skills.InstalledSkillHash(e)
	return !ok || digest != recorded
}

func skillUpdateUnchanged(update *skillReinstall) bool {
	entry, ok := skills.NewLockFile().Get(update.row.Name)
	return ok && entry.Str("source") == update.row.Source && entry.Str("identifier") == update.row.Identifier && entry.Str("content_hash") == update.row.CurrentHash && (update.overwriteLocal || !hasSkillEdits(entry))
}

func applySkillUpdates(c *Ctx, updates []skills.CheckRow, force bool) int {
	w := c.Stdout
	if len(updates) == 0 {
		hubPrint(w, "[dim]No updates available.[/]\n")
		return 0
	}
	var skipped, failed []string
	for _, row := range updates {
		current, ok := skills.NewLockFile().Get(row.Name)
		if !ok {
			failed = append(failed, row.Name)
			continue
		}
		if !force && hasSkillEdits(current) {
			skipped = append(skipped, row.Name)
			hubPrint(w, fmt.Sprintf("[yellow]Skipping:[/] %s — you have local edits (update would overwrite them).", row.Name))
			continue
		}
		category := filepath.Dir(current.Str("install_path"))
		if category == "." {
			category = ""
		}
		hubPrint(w, "[bold]Updating:[/] "+row.Name)
		// Update --force only authorizes replacing local edits. It never
		// overrides the security verdict of the downloaded replacement.
		update := &skillReinstall{row: row, overwriteLocal: force}
		if installSkillFrom(c, row.Identifier, category, false, true, row.Name, update) != 0 {
			failed = append(failed, row.Name)
		}
	}
	if n := len(updates) - len(skipped) - len(failed); n > 0 {
		hubPrint(w, fmt.Sprintf("[bold green]Updated %d skill(s).[/]\n", n))
	}
	if len(skipped) > 0 {
		sort.Strings(skipped)
		hubPrint(w, fmt.Sprintf("[dim]%d skill(s) kept your local edits: %s.[/]", len(skipped), strings.Join(skipped, ", ")))
		hubPrint(w, "[dim]Overwrite with: hermes skills update <name> --force[/]\n")
	}
	if len(failed) > 0 {
		sort.Strings(failed)
		hubPrint(w, "[bold red]Not updated:[/] "+strings.Join(failed, ", ")+" (see the messages above).\n")
		return 1
	}
	return 0
}
