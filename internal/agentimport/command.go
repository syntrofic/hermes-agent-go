package agentimport

import (
	"bufio"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
)

func (o Options) line(text, color string) { fmt.Fprintln(o.Out, config.Color(text, color)) }
func (o Options) info(s string)           { o.line("  "+s, config.ColorDim) }
func (o Options) header(s string)         { o.line("\n  "+s, config.ColorYellow) }
func (o Options) problem(s string)        { o.line("✗ "+s, config.ColorRed) }
func (o Options) success(s string)        { o.line("✓ "+s, config.ColorGreen) }

func (o Options) printReport(r report, dry bool) {
	result, title, summary := "Import Results", "✓ Imported", "imported"
	if dry {
		result, title, summary = "Dry Run Results", "✓ Would import", "would import"
	}
	fmt.Fprintln(o.Out)
	o.header(result)
	if dry {
		o.info("No files were modified. This is a preview of what would happen.")
	}
	fmt.Fprintln(o.Out)
	var parts []string
	for _, g := range []struct{ status, color, label, summary string }{
		{"imported", config.ColorGreen, title, summary},
		{"conflict", config.ColorYellow, "⚠ Conflicts (skipped — use --overwrite to force)", "conflict(s)"},
		{"skipped", config.ColorDim, "─ Skipped", "skipped"},
		{"error", config.ColorRed, "✗ Errors", "error(s)"},
	} {
		count := r.Counts[g.status]
		if count == 0 {
			continue
		}
		o.line("  "+g.label+":", g.color)
		for _, it := range r.Items {
			if it.Status != g.status {
				continue
			}
			tail := " " + it.Reason
			if g.status == "imported" {
				tail = "→ " + it.Destination
				if o.UserHome != "" {
					tail = strings.ReplaceAll(tail, o.UserHome, "~")
				}
			}
			fmt.Fprintf(o.Out, "      %-22s %s\n", it.Kind, tail)
		}
		fmt.Fprintln(o.Out)
		parts = append(parts, fmt.Sprintf("%d %s", count, g.summary))
	}
	if len(r.Secrets) > 0 {
		o.line("  ⚷ Secrets stripped (never imported):", config.ColorYellow)
		for _, name := range r.Secrets {
			fmt.Fprintln(o.Out, "      "+name)
		}
		if o.FromSetup {
			o.info("Re-add them deliberately in " + o.Display + "/.env.")
		} else {
			o.info("Re-add credentials deliberately via 'hermes setup' or the profile's .env.")
		}
		fmt.Fprintln(o.Out)
	}
	if len(parts) > 0 {
		o.info("Summary: " + strings.Join(parts, ", "))
	}
}

func quotePath(p string) string {
	if regexp.MustCompile(`^[a-zA-Z0-9_@%+=:,./-]+$`).MatchString(p) {
		return p
	}
	return "'" + strings.ReplaceAll(p, "'", "'\"'\"'") + "'"
}
func (o Options) confirm(explicit string) bool {
	if o.Yes {
		return true
	}
	if !o.Interactive || o.In == nil {
		o.info("Non-interactive session — preview only.")
		args, extra := "", ""
		if explicit != "" {
			args = " --source " + quotePath(explicit)
		}
		if explicit == "-" {
			extra = " (piping the reply in again)"
		}
		o.info("To execute, re-run with: hermes import-agent " + o.Agent + args + " --yes" + extra)
		return false
	}
	fmt.Fprint(o.Out, "  Proceed with import? [Y/n] ")
	ans, err := bufio.NewReader(o.In).ReadString('\n')
	if err != nil && ans == "" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(ans)) {
	case "yes", "y", "":
		return true
	}
	o.info("Import cancelled.")
	return false
}

func (o Options) banner() {
	for _, s := range []string{"┌─────────────────────────────────────────────────────────┐", "│          ☤ Hermes — Import From Another Agent          │", "└─────────────────────────────────────────────────────────┘"} {
		o.line(s, "\033[35m")
	}
}
func (o Options) settings(label string) {
	fmt.Fprintln(o.Out)
	o.header("Import Settings")
	o.info("Agent:       " + o.Agent)
	o.info("Source:      " + label)
	o.info("Target:      " + o.Home)
	overwrite := "no (skip conflicts)"
	if o.Overwrite {
		overwrite = "yes"
	}
	o.info("Overwrite:   " + overwrite)
	secrets := "Secrets:     never imported"
	if !o.FromSetup {
		secrets += " — run 'hermes setup' for credentials"
	}
	o.info(secrets)
}
func (o Options) applyImport(explicit string, run func(bool) report) int {
	preview := run(false)
	fmt.Fprintln(o.Out)
	if preview.Counts["imported"] == 0 && preview.Counts["conflict"] == 0 {
		o.info("Nothing to import from " + o.Agent + ".")
		o.printReport(preview, true)
		if preview.Counts["error"] > 0 {
			return 1
		}
		return 0
	}
	o.header(fmt.Sprintf("Import Preview — %d item(s) would be imported", preview.Counts["imported"]))
	o.info("No changes have been made yet. Review the list below:")
	o.printReport(preview, true)
	if o.DryRun {
		return 0
	}
	fmt.Fprintln(o.Out)
	if !o.confirm(explicit) {
		return 0
	}
	applied := run(true)
	o.printReport(applied, false)
	o.reportJobs(applied.Jobs)
	if defaultDir[o.Agent] != "" {
		if err := o.register(applied, applied.Counts["error"] == 0); err != nil {
			o.problem("Could not update import sync manifest: " + err.Error())
			return 1
		}
		o.info("Source registered for sync — re-run 'hermes import-agent --sync' any time to pull in changes.")
	}
	fmt.Fprintln(o.Out)
	problems := applied.Counts["error"]
	if problems != 0 {
		o.problem(fmt.Sprintf("Import finished with %d error(s); see the list above.", problems))
	} else {
		o.success("Import complete.")
	}
	if o.FromSetup {
		o.info("API keys and credentials were NOT imported.")
	} else {
		o.info("API keys and credentials were NOT imported — run 'hermes setup' to configure providers, or add them to " + o.Display + "/.env.")
	}
	if problems != 0 {
		return 1
	}
	return 0
}

func (o Options) Run() int {
	if o.Sync {
		return o.syncAgents()
	}
	if o.Agent == "openclaw" {
		return o.openClaw()
	}
	if o.Agent == "grok-bot" || o.Agent == "openbot" {
		return o.runBots()
	}
	if defaultDir[o.Agent] == "" {
		return 2
	}
	explicit := o.Source
	if explicit == "" {
		o.Source = filepath.Join(o.UserHome, defaultDir[o.Agent])
	}
	fmt.Fprintln(o.Out)
	o.banner()
	real, e := filepath.EvalSymlinks(o.Source)
	if e != nil || !dir(real) {
		fmt.Fprintln(o.Out)
		o.problem("Agent directory not found: " + o.Source)
		o.info("Specify a custom path: hermes import-agent " + o.Agent + " --source /path/to/" + defaultDir[o.Agent])
		return 1
	}
	o.settings(o.Source)
	o.Source, _ = filepath.Abs(real)
	return o.applyImport(explicit, func(execute bool) report {
		a := importer{Options: o, execute: execute}
		return a.run()
	})
}
