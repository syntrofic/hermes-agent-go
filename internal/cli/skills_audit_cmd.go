package cli

import (
	"fmt"
	"os"
	"path/filepath"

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
