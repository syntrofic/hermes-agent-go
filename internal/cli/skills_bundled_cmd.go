package cli

import (
	"bufio"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/rich"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
	"github.com/syntrofic/hermes-agent-go/internal/slash"
)

// Official hermes_cli/skills_hub.py do_list / do_list_modified / do_diff / do_reset / do_opt_out /
// do_opt_in / do_repair_official.
func init() {
	Register("skills list", skillsHandler(cmdSkillsList))
	Register("skills list-modified", skillsHandler(cmdSkillsListModified))
	Register("skills diff", skillsHandler(cmdSkillsDiff))
	Register("skills reset", skillsHandler(cmdSkillsReset))
	Register("skills opt-out", skillsHandler(cmdSkillsOptOut))
	Register("skills opt-in", skillsHandler(cmdSkillsOptIn))
	Register("skills repair-official", skillsHandler(cmdSkillsRepairOfficial))
}

// hubConfirm is _confirm(): `Confirm [y/N]: `; EOF counts as no.
func hubConfirm(c *Ctx) bool {
	fmt.Fprint(c.Stdout, "Confirm [y/N]: ")
	line, err := bufio.NewReader(c.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return false
	}
	v := strings.ToLower(strings.TrimSpace(line))
	return v == "y" || v == "yes"
}

// hubConfirmOrCancel is _confirm_or_cancel.
func hubConfirmOrCancel(c *Ctx, cancel string, lines ...string) bool {
	for _, l := range lines {
		hubPrint(c.Stdout, l)
	}
	if hubConfirm(c) {
		return true
	}
	if cancel == "" {
		cancel = "[dim]Cancelled.[/]\n"
	}
	hubPrint(c.Stdout, cancel)
	return false
}

func hubPrintListed(w io.Writer, label string, items []string) {
	if len(items) > 0 {
		hubPrint(w, fmt.Sprintf("[dim]%s: %s[/]", label, strings.Join(items, ", ")))
	}
}

var trustStyle = map[string]string{"builtin": "bright_cyan", "trusted": "green", "community": "yellow", "local": "dim"}

// trustCell is _trust_cell.
func trustCell(level, source string) string {
	label := level
	if source == "official" {
		label = "official"
	}
	st, ok := trustStyle[level]
	if !ok {
		st = "dim"
	}
	return "[" + st + "]" + label + "[/]"
}

// skillCommandCollisionNote is agent.skill_commands.skill_command_collision_note.
func skillCommandCollisionNote(name string) string {
	slug := slugifySkillName(name)
	if slug == "" {
		return ""
	}
	if slash.Resolve(slug) == nil {
		if _, retired := slash.RetiredReplacement[slash.NormalizeName(slug)]; !retired {
			return ""
		}
	}
	return fmt.Sprintf("slash command /%s unavailable — name taken by built-in; use /skill %s", slug, name)
}

func listCategory(e skills.Entry) string {
	dirs := []string{skills.SkillsDir()}
	for _, r := range skills.SearchRoots(skills.LoadOptsFromConfig(skills.ScanOpts{})) {
		if r.Tier == skills.TierExternal {
			dirs = append(dirs, r.Dir)
		}
	}
	for _, d := range dirs {
		rel, err := filepath.Rel(d, e.Path)
		if err != nil || strings.HasPrefix(rel, "..") {
			continue
		}
		if parts := strings.Split(filepath.ToSlash(rel), "/"); len(parts) >= 3 {
			return parts[0]
		}
	}
	return ""
}

func cmdSkillsList(c *Ctx) int {
	w := c.Stdout
	srcFilter := strArg(c, "source")
	if srcFilter == "" {
		srcFilter = "all"
	}
	enabledOnly := boolArg(c, "enabled_only")
	skills.EnsureHubDirs()
	hub := map[string]skills.LockEntry{}
	for _, e := range skills.NewLockFile().ListInstalled() {
		hub[e.Name] = e
	}
	builtin := skills.ReadManifest()
	opts := skills.LoadOptsFromConfig(skills.ScanOpts{})
	disabled := map[string]bool{}
	for _, n := range skills.DisabledNames(opts) {
		disabled[n] = true
	}
	scanOpts := opts
	scanOpts.Disabled, scanOpts.PlatformDisabled = []string{}, map[string][]string{}
	type row struct {
		name, cat string
		tier      int
	}
	var rows []row
	for _, e := range skills.Scan(scanOpts) {
		if e.LoadName == "" || !e.Compatible {
			continue
		}
		rows = append(rows, row{e.LoadName, listCategory(e), e.Tier})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].cat != rows[j].cat {
			return rows[i].cat < rows[j].cat
		}
		return rows[i].name < rows[j].name
	})
	title := "Installed Skills"
	if enabledOnly {
		title += " (enabled only)"
	}
	t := &rich.Table{Title: title, Columns: []rich.Column{{Header: "Name", Style: "bold cyan"},
		{Header: "Category", Style: "dim"}, {Header: "Source", Style: "dim"}, {Header: "Trust", Style: "dim"}, {Header: "Status", Style: "dim"}}}
	counts := map[string]int{}
	en, dis := 0, 0
	labels := map[int]string{skills.TierProject: "project", skills.TierCreateDir: "create_dir", skills.TierExternal: "external"}
	for _, r := range rows {
		var srcType, srcDisp, trust string
		if h, ok := hub[r.name]; ok {
			srcType = "hub"
			srcDisp = "hub"
			if h.Has("source") {
				srcDisp = pyval.Str(h.M.M["source"])
			}
			trust = "community"
			if h.Has("trust_level") {
				trust = pyval.Str(h.M.M["trust_level"])
			}
		} else {
			srcType = "local"
			if _, ok := builtin[r.name]; ok {
				srcType = "builtin"
			}
			trust, srcDisp = srcType, srcType
			if l, ok := labels[r.tier]; ok {
				srcDisp = l
			}
		}
		isEnabled := !disabled[r.name]
		if (srcFilter != "all" && srcFilter != srcType) || (enabledOnly && !isEnabled) {
			continue
		}
		counts[srcType]++
		status := "[bold green]enabled[/]"
		if isEnabled {
			en++
		} else {
			dis++
			status = "[dim red]disabled[/]"
		}
		if note := skillCommandCollisionNote(r.name); note != "" {
			status += "\n[yellow]" + note + "[/]"
		}
		t.Rows = append(t.Rows, []string{r.name, r.cat, srcDisp, trustCell(trust, srcDisp), status})
	}
	fmt.Fprint(w, t.Render(rich.Width()))
	tail := fmt.Sprintf("%d enabled, %d disabled", en, dis)
	if enabledOnly {
		tail = fmt.Sprintf("%d enabled shown", en)
	}
	hubPrint(w, fmt.Sprintf("[dim]%d hub-installed, %d builtin, %d local — %s[/]\n", counts["hub"], counts["builtin"], counts["local"], tail))
	return 0
}

func cmdSkillsListModified(c *Ctx) int {
	w := c.Stdout
	mod := skills.ListUserModifiedBundled()
	if boolArg(c, "json") {
		names := []any{}
		for _, m := range mod {
			names = append(names, m.Name)
		}
		hubPrint(w, skills.PyJSONCompact(names, true))
		return 0
	}
	if len(mod) == 0 {
		hubPrint(w, "[dim]No user-modified bundled skills — everything tracks upstream.[/]\n")
		return 0
	}
	hubPrint(w, fmt.Sprintf("\n[bold]%d user-modified bundled skill(s)[/] [dim](kept as-is by `hermes update`):[/]", len(mod)))
	for _, m := range mod {
		hubPrint(w, "  [yellow]~[/] "+m.Name)
	}
	fmt.Fprintln(w)
	hubPrint(w, "[dim]See changes:   hermes skills diff <name>[/]")
	hubPrint(w, "[dim]Resume updates: hermes skills reset <name>          (keep your copy, re-baseline)[/]")
	hubPrint(w, "[dim]Revert to stock: hermes skills reset <name> --restore[/]\n")
	return 0
}

func printDiffLine(w io.Writer, line string) {
	for _, ps := range [][2]string{{"+", "green"}, {"-", "red"}, {"@@", "cyan"}} {
		if strings.HasPrefix(line, ps[0]) && !strings.HasPrefix(line, strings.Repeat(ps[0], 3)) {
			hubPrint(w, "["+ps[1]+"]"+line+"[/]")
			return
		}
	}
	hubPrint(w, line)
}

func cmdSkillsDiff(c *Ctx) int {
	w := c.Stdout
	name := strArg(c, "name")
	r := skills.DiffBundledSkill(name)
	if !r.OK {
		hubPrintError(w, r.Message)
		return 0
	}
	if !r.Modified {
		hubPrint(w, "[green]"+r.Message+"[/]\n")
		return 0
	}
	hubPrint(w, "\n[bold]"+r.Message+"[/]\n")
	for _, d := range r.Diffs {
		switch d.Status {
		case "modified":
			for _, l := range skills.PySplitlines(d.Diff, false) {
				printDiffLine(w, l)
			}
		case "added":
			hubPrint(w, "[green]+ only in your copy:[/] "+d.Path)
		case "removed":
			hubPrint(w, "[red]- only in stock:[/] "+d.Path)
		default:
			hubPrint(w, "[yellow]~ "+d.Path+":[/] binary file differs")
		}
	}
	fmt.Fprintln(w)
	hubPrint(w, "[dim]Revert with: hermes skills reset "+name+" --restore[/]\n")
	return 0
}

func cmdSkillsReset(c *Ctx) int {
	w := c.Stdout
	name := strArg(c, "name")
	restore := boolArg(c, "restore")
	if !boolArg(c, "yes") && restore && !hubConfirmOrCancel(c, "",
		"\n[bold]Restore '"+name+"' from bundled source?[/]",
		"[dim]This will DELETE your current copy and re-copy the bundled version.[/]") {
		return 0
	}
	r := skills.ResetBundledSkill(name, restore)
	if !r.OK {
		hubPrintError(w, r.Message)
		return 0
	}
	hubPrint(w, "[bold green]"+r.Message+"[/]")
	if r.Synced != nil {
		hubPrintListed(w, "Copied", r.Synced.Copied)
		hubPrintListed(w, "Updated", r.Synced.Updated)
	}
	fmt.Fprintln(w)
	return 0
}

func cmdSkillsOptOut(c *Ctx) int {
	w := c.Stdout
	res := skills.SetBundledSkillsOptOut(true)
	if !res.OK {
		hubPrintError(w, res.Message)
		return 0
	}
	hubPrint(w, "[bold green]"+res.Message+"[/]")
	hubPrint(w, "[dim]Marker: "+res.Marker+"[/]")
	if !boolArg(c, "remove") {
		hubPrint(w, "[dim]Existing skills on disk were left in place. Re-run with --remove to also delete unmodified bundled skills.[/]\n")
		return 0
	}
	preview := skills.RemovePristineBundled(true)
	if len(preview.Removed) == 0 {
		hubPrint(w, "[dim]No pristine bundled skills to remove (nothing tracked, or all are user-modified/local).[/]\n")
		return 0
	}
	hubPrint(w, fmt.Sprintf("\n[bold]Will remove %d unmodified bundled skill(s):[/]", len(preview.Removed)))
	hubPrint(w, "[dim]"+strings.Join(preview.Removed, ", ")+"[/]")
	if len(preview.Skipped) > 0 {
		hubPrint(w, fmt.Sprintf("[dim]Keeping %d (user-modified or non-bundled).[/]", len(preview.Skipped)))
	}
	if !boolArg(c, "yes") && !hubConfirmOrCancel(c, "[dim]Marker kept; no skills deleted.[/]\n",
		"[dim]This deletes the on-disk copies. User-edited and hub/local skills are NOT touched.[/]") {
		return 0
	}
	r := skills.RemovePristineBundled(false)
	hubPrint(w, "[bold green]"+r.Message+"[/]")
	hubPrintListed(w, "Removed", r.Removed)
	fmt.Fprintln(w)
	return 0
}

func cmdSkillsOptIn(c *Ctx) int {
	w := c.Stdout
	res := skills.SetBundledSkillsOptOut(false)
	if !res.OK {
		hubPrintError(w, res.Message)
		return 0
	}
	hubPrint(w, "[bold green]"+res.Message+"[/]")
	if boolArg(c, "sync") {
		r := skills.SyncSkills(nil)
		hubPrint(w, fmt.Sprintf("[dim]Re-seeded %d bundled skill(s).[/]", len(r.Copied)))
	}
	fmt.Fprintln(w)
	return 0
}

func cmdSkillsRepairOfficial(c *Ctx) int {
	w := c.Stdout
	name := strArg(c, "name")
	restore := boolArg(c, "restore")
	if restore && !boolArg(c, "yes") && !hubConfirmOrCancel(c, "",
		"\n[bold]Restore official optional skill '"+name+"' from repo source?[/]",
		"[dim]Existing matching active copies will be moved to a restore backup before copying the official source.[/]") {
		return 0
	}
	r := skills.RestoreOfficialOptionalSkill(name, restore)
	if !r.OK {
		msg := r.Message
		if msg == "" {
			msg = "Repair failed"
		}
		hubPrintError(w, msg)
		return 0
	}
	hubPrint(w, "[bold green]"+r.Message+"[/]")
	hubPrintListed(w, "Restored", r.Restored)
	hubPrintListed(w, "Backfilled provenance", r.Backfilled)
	if len(r.BackedUp) > 0 {
		hubPrint(w, "[dim]Backed up: "+strings.Join(r.BackedUp, ", ")+"[/]")
		hubPrint(w, "[dim]Backup dir: "+r.BackupDir+"[/]")
	}
	fmt.Fprintln(w)
	return 0
}

var _ = config.Load
var _ = home.Dir

func init() { Register("skills uninstall", skillsHandler(cmdSkillsUninstall)) }

// cmdSkillsUninstall is official do_uninstall (exit 1 when the removal was refused).
func cmdSkillsUninstall(c *Ctx) int {
	w := c.Stdout
	name := strArg(c, "name")
	if !boolArg(c, "yes") && !hubConfirmOrCancel(c, "", "\n[bold]Uninstall '"+name+"'?[/]") {
		return 0
	}
	ok, msg := skills.UninstallSkill(name)
	if !ok {
		hubPrintError(w, msg)
		return 1
	}
	hubPrint(w, "[bold green]"+msg+"[/]\n")
	return 0
}
