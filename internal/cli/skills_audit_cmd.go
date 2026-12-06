package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/rich"

	"github.com/syntrofic/hermes-agent-go/internal/rich"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
	"golang.org/x/term"
)

func init() {
	Register("skills audit", skillsHandler(cmdSkillsAudit))
	Register("skills config", skillsHandler(cmdSkillsConfig))
}

func stdinIsTerminalReader() bool {
	return term.IsTerminal(int(os.Stdin.Fd()))
}

// cmdSkillsConfig is official main_agent_cmds: TTY gate then curses UI (interactive not yet ported).
func cmdSkillsConfig(c *Ctx) int {
	if !stdinIsTerminalReader() {
		fmt.Fprintf(c.Stderr, "Error: 'hermes skills config' requires an interactive terminal.\n"+
			"It cannot be run through a pipe or non-interactive subprocess.\n"+
			"Run it directly in your terminal instead.\n")
		return 1
	}
	hubPrintError(c.Stdout, "skills config interactive UI is not implemented yet in hermes-agent-go")
	return 70
}

// cmdSkillsAudit is official do_audit.
func cmdSkillsAudit(c *Ctx) int {
	w := c.Stdout
	name := strArg(c, "name")
	deep := boolArg(c, "deep")
	installed := skills.NewLockFile().ListInstalled()
	if len(installed) == 0 {
		hubPrint(w, "[dim]No hub-installed skills to audit.[/]\n")
		return 0
	}
	var targets []skills.LockEntry
	if name != "" {
		for _, e := range installed {
			if e.Name == name {
				targets = append(targets, e)
			}
		}
		if len(targets) == 0 {
			hubPrintError(w, fmt.Sprintf("'%s' is not a hub-installed skill.", name))
			return 0
		}
	} else {
		targets = installed
	}
	hubPrint(w, fmt.Sprintf("\n[bold]Auditing %d skill(s)...[/]\n", len(targets)))
	root := skills.SkillsDir()
	for _, entry := range targets {
		ip := entry.Str("install_path")
		skillPath := filepath.Join(root, ip)
		if !existsPath(skillPath) {
			hubPrint(w, fmt.Sprintf("[yellow]Warning:[/] %s — path missing: %s", entry.Name, ip))
			continue
		}
		src := skills.UntrustedScanSource(entry.Str("identifier"), entry.Str("source"))
		hubPrint(w, skills.FormatScanReport(skills.ScanSkill(skillPath, src, "")))
		if deep {
			hubPrint(w, skills.FormatASTReport(skills.ASTScanPath(skillPath), entry.Name))
		}
		hubPrint(w, "")
	}
	return 0
}

func existsPath(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func init() { Register("skills check", skillsHandler(cmdSkillsCheck)) }

// cmdSkillsCheck is official do_check.
func cmdSkillsCheck(c *Ctx) int {
	w := c.Stdout
	name := strArg(c, "name")
	fetch := func(identifier, source string) (string, bool) {
		for _, s := range skills.DefaultSources() {
			if source != "" && s.SourceID() != source {
				continue
			}
			if b := s.Fetch(identifier); b != nil {
				return skills.BundleContentHash(b), true
			}
		}
		return "", false
	}
	results := skills.CheckForSkillUpdates(name, fetch)
	if len(results) == 0 {
		hubPrint(w, "[dim]No hub-installed skills to check.[/]\n")
		return 0
	}
	t := &rich.Table{Title: "Skill Updates", Columns: []rich.Column{
		{Header: "Name", Style: "bold cyan"},
		{Header: "Source"},
		{Header: "Status"},
	}}
	updateCount := 0
	var orphaned []string
	for _, e := range results {
		t.Rows = append(t.Rows, []string{e.Name, e.Source, e.Status})
		if e.Status == "update_available" {
			updateCount++
		}
		if e.Status == "orphaned" {
			orphaned = append(orphaned, e.Name)
		}
	}
	fmt.Fprint(w, t.Render(rich.Width()))
	hubPrint(w, fmt.Sprintf("[dim]%d update(s) available across %d checked skill(s)[/]\n", updateCount, len(results)))
	if len(orphaned) > 0 {
		hubPrint(w, "[yellow]Orphaned:[/] "+strings.Join(orphaned, ", ")+" — lock-file entries whose local "+
			"directory is missing or replaced by a non-directory. For missing directories, "+
			"remove the stale entry with: hermes skills uninstall <name>\n")
	}
	return 0
}
