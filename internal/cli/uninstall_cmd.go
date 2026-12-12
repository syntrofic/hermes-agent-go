package cli

import (
	"fmt"
	"path/filepath"
	"strings"
)

func init() { Register("uninstall", cmdUninstall) }

func cmdUninstall(c *Ctx) int {
	dry, yes := boolArg(c, "dry_run"), boolArg(c, "yes")
	data, gui, full := boolArg(c, "data"), boolArg(c, "gui"), boolArg(c, "full")
	summary := boolArg(c, "gui_summary")
	command := "uninstall"
	if data {
		command += " --data"
	} else if gui {
		command += " --gui"
	}
	if !summary && !dry && !yes && !whatsappInteractive(c, command) {
		return 1
	}
	l, err := uninstallDetect()
	if err != nil {
		return uninstallWarning(c, err)
	}
	if summary {
		fmt.Fprintln(c.Stdout, l.guiSummary())
		return 0
	}
	if !data && !l.removable() {
		fmt.Fprint(c.Stdout, "\n"+l.refusal()+"\n\n")
		return 1
	}
	if userdata := strArg(c, "desktop_userdata"); userdata != "" {
		if filepath.Clean(userdata) != l.desktop {
			return uninstallWarning(c, fmt.Errorf("desktop data directory must match the standard Hermes app location: %s", l.desktop))
		}
	}
	if err := l.guard(); err != nil {
		uninstallWarning(c, err)
		if !data {
			fmt.Fprintf(c.Stdout, "→ Nothing was removed. HERMES_HOME is %s: check where it is set (shell profile, service environment, or a Hermes .env file).\n", l.dir)
		}
		return 1
	}
	p := uninstallPlan{layout: l}
	if data {
		if err := p.dataEntries(false, false); err != nil {
			return uninstallWarning(c, err)
		}
		if len(p.targets) == 0 {
			fmt.Fprintf(c.Stdout, "No Hermes user data found in %s.\n", l.dir)
			return 0
		}
		fmt.Fprint(c.Stdout, "Data-only removal: installed code and other profiles stay intact.\nWill remove:\n")
		for _, target := range p.targets {
			fmt.Fprintln(c.Stdout, "  "+target.path)
		}
		if len(p.keep) != 0 {
			fmt.Fprintln(c.Stdout, "Kept intact:")
			for _, path := range p.keep {
				fmt.Fprintln(c.Stdout, "  "+path)
			}
		}
		if dry {
			fmt.Fprintln(c.Stdout, "Dry run: no data or processes changed.")
			return 0
		}
		if !yes && !uninstallConfirm(c, "to remove this home's data") {
			return 0
		}
		return p.execute(c, true, "Hermes data removed.")
	}
	if gui {
		return p.guiMode(c, dry, yes)
	}
	if dry {
		l.dryRun(c, full)
		return 0
	}
	profiles := false
	if !yes {
		fmt.Fprintf(c.Stdout, "\nHermes Agent Uninstaller\n\n  Code:    %s\n  Config:  %s\n  Secrets: %s\n\n", l.codePath(), filepath.Join(l.dir, "config.yaml"), filepath.Join(l.dir, ".env"))
		fmt.Fprint(c.Stdout, "  1) Keep data - Remove code only, keep configs/sessions/logs\n  2) Full uninstall - Remove everything including all data\n  3) Cancel - Don't uninstall\n\n")
		choice, ok := authInput(c, "Select option [1/2/3]: ")
		if !ok || choice != "1" && choice != "2" {
			fmt.Fprintln(c.Stdout, "\nUninstall cancelled.")
			return 0
		}
		full = choice == "2"
		if full && !l.named {
			if dirs := l.profiles(); len(dirs) != 0 {
				fmt.Fprintln(c.Stdout, "Other profiles will NOT be removed by default.")
				for _, dir := range dirs {
					fmt.Fprintln(c.Stdout, "  "+dir)
				}
				answer, ok := authInput(c, "Also remove these named profiles? [y/N]: ")
				if !ok {
					return 0
				}
				profiles = strings.EqualFold(answer, "y") || strings.EqualFold(answer, "yes")
			}
		}
	}
	if err := p.code(); err != nil {
		return uninstallWarning(c, err)
	}
	if full {
		if err := p.dataEntries(true, profiles); err != nil {
			return uninstallWarning(c, err)
		}
	}
	if !yes {
		fmt.Fprintln(c.Stdout, "Will remove:")
		for _, target := range p.targets {
			fmt.Fprintln(c.Stdout, "  "+target.path)
		}
		if !uninstallConfirm(c, "to confirm") {
			return 0
		}
	}
	return p.execute(c, false, "Hermes Agent uninstalled.")
}

func uninstallWarning(c *Ctx, err error) int {
	fmt.Fprintln(c.Stdout, "⚠ "+peerDisplay(err.Error()))
	return 1
}

func uninstallConfirm(c *Ctx, action string) bool {
	answer, ok := authInput(c, "Type 'yes' "+action+": ")
	if !ok || !strings.EqualFold(answer, "yes") {
		fmt.Fprintln(c.Stdout, "\nUninstall cancelled.")
		return false
	}
	return true
}

func (l uninstallLayout) codePath() string {
	if l.steward == "standalone" {
		return l.executable
	}
	return l.project
}

func (l uninstallLayout) dryRun(c *Ctx, full bool) {
	fmt.Fprint(c.Stdout, "\nDry run: no files, services, or environment entries will be changed.\n\nWould inspect/remove:\n  • Gateway services and standalone gateway processes\n  • Hermes PATH entries from shell configs / Windows User PATH\n  • Hermes wrapper scripts and Hermes-managed node/npm/npx symlinks\n  • Desktop Chat GUI artifacts\n")
	fmt.Fprintln(c.Stdout, "  • Code checkout: "+l.codePath())
	if !full {
		fmt.Fprintln(c.Stdout, "  • Keep Hermes config/data: "+l.dir)
		if uninstallExists(l.desktop) {
			fmt.Fprintln(c.Stdout, "  • Keep desktop app data: "+l.desktop)
		}
	} else {
		fmt.Fprintln(c.Stdout, "  • Hermes config/data: "+l.dir)
		if uninstallPlatform == "darwin" {
			fmt.Fprintln(c.Stdout, "  • macOS: dashboard/serve launchd jobs, Electron + setup caches")
		}
		if uninstallExists(l.desktop) {
			fmt.Fprintln(c.Stdout, "  • Desktop app data: "+l.desktop)
		}
		if profiles := l.profiles(); !l.named && len(profiles) > 0 {
			fmt.Fprintln(c.Stdout, "  • Named profiles (interactive uninstall asks before removing):")
			for _, path := range profiles {
				fmt.Fprintf(c.Stdout, "    - %s: %s\n", filepath.Base(path), path)
			}
		}
	}
	fmt.Fprintln(c.Stdout)
}

func (p *uninstallPlan) guiMode(c *Ctx, dry, yes bool) int {
	l := p.layout
	fmt.Fprint(c.Stdout, "\n┌─────────────────────────────────────────────────────────┐\n│         ☤ Hermes Chat GUI Uninstaller                  │\n└─────────────────────────────────────────────────────────┘\n\n")
	if !l.hasGUI() {
		fmt.Fprintln(c.Stdout, "No Hermes Chat GUI installation was found.")
		fmt.Fprintf(c.Stdout, "  Checked: %s, and the standard app locations for this OS.\n", l.dir)
		return 0
	}
	if err := p.addGUI(true); err != nil {
		return uninstallWarning(c, err)
	}
	fmt.Fprint(c.Stdout, "This removes the Chat GUI only. The Hermes agent stays installed.\n\nWill remove:\n")
	for _, target := range p.targets {
		label := ""
		switch target.path {
		case l.record:
			label = "  (desktop install record)"
		case l.desktop:
			label = "  (desktop app data)"
		}
		fmt.Fprintln(c.Stdout, "  • "+target.path+label)
	}
	fmt.Fprintln(c.Stdout)
	if l.installed {
		fmt.Fprintf(c.Stdout, "Kept intact:\n  • The Hermes agent at %s\n  • Your config, sessions, and secrets under %s\n", l.codePath(), l.dir)
		if modules := filepath.Join(l.project, "node_modules"); uninstallExists(modules) {
			fmt.Fprintln(c.Stdout, "  • Shared workspace dependencies at "+modules)
		}
		fmt.Fprintln(c.Stdout)
	}
	if dry {
		fmt.Fprintln(c.Stdout, "Dry run: no files or processes changed.")
		return 0
	}
	if !yes && !uninstallConfirm(c, "to remove the Chat GUI") {
		return 0
	}
	return p.execute(c, false, "Chat GUI uninstalled. The Hermes agent is still installed.")
}

func (p *uninstallPlan) execute(c *Ctx, dataOnly bool, done string) int {
	if err := p.apply(dataOnly); err != nil {
		return uninstallWarning(c, err)
	}
	for _, t := range p.targets {
		fmt.Fprintln(c.Stdout, "✓ Removed "+t.path)
	}
	fmt.Fprintln(c.Stdout, "✓ "+done)
	return 0
}
