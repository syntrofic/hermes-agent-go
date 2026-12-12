package agentimport

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/backup"
	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
)

type claw struct {
	importer
	src, cfg                     obj
	workspace, output, timestamp string
	env, original, updates       map[string]string
	rawEnv, rawConfig            []byte
}

var brandPattern = regexp.MustCompile(`(?i)\b(?:Open[\s-]?Claw|ClawdBot|MoltBot)\b`)

func rebrand(s string) string {
	return brandPattern.ReplaceAllStringFunc(s, func(name string) string {
		if name == strings.ToLower(name) {
			return "hermes"
		}
		return "Hermes"
	})
}
func at(m obj, path string) any {
	parts := strings.Split(path, ".")
	for _, k := range parts[:len(parts)-1] {
		m = sub(m, k)
	}
	return m[parts[len(parts)-1]]
}
func putValue(m obj, path string, v any) {
	parts := strings.Split(path, ".")
	for _, k := range parts[:len(parts)-1] {
		m = child(m, k)
	}
	m[parts[len(parts)-1]] = v
}
func (o Options) openClaw() int {
	if o.Preset == "" {
		o.Preset = "full"
	}
	if o.SkillConflict == "" {
		o.SkillConflict = "skip"
	}
	if o.Source == "" {
		for _, name := range []string{".openclaw", ".clawdbot", ".moltbot"} {
			p := filepath.Join(o.UserHome, name)
			if dir(p) {
				o.Source = p
				break
			}
		}
		if o.Source == "" {
			o.Source = filepath.Join(o.UserHome, ".openclaw")
		}
	}
	fmt.Fprintln(o.Out)
	for _, line := range []string{"┌" + strings.Repeat("─", 57) + "┐", fmt.Sprintf("│          ☤ Hermes — %-35s│", "OpenClaw Migration"), "└" + strings.Repeat("─", 57) + "┘"} {
		o.line(line, "\033[35m")
	}
	if !dir(o.Source) {
		fmt.Fprintln(o.Out)
		o.problem("OpenClaw directory not found: " + o.Source)
		o.info("Make sure your OpenClaw installation is at the expected path.")
		o.info("You can specify a custom path: hermes import-agent openclaw --source /path/to/.openclaw")
		return 1
	}
	fmt.Fprintln(o.Out)
	o.header("Migration Settings")
	o.info("Source:      " + o.Source)
	o.info("Target:      " + o.Home)
	o.info("Preset:      " + o.Preset)
	overwrite := "no (skip conflicts)"
	if o.Overwrite {
		overwrite = "yes"
	}
	secrets := "no"
	if o.MigrateSecrets {
		secrets = "yes (allowlisted only)"
	}
	o.info("Overwrite:   " + overwrite)
	o.info("Secrets:     " + secrets)
	if o.SkillConflict != "skip" {
		o.info("Skill conflicts: " + o.SkillConflict)
	}
	if o.WorkspaceTarget != "" {
		o.info("Workspace:   " + o.WorkspaceTarget)
	}
	fmt.Fprintln(o.Out)
	source, err := filepath.Abs(o.Source)
	if err != nil {
		return 1
	}
	o.Source = source
	preview := o.clawPlan(false)
	count, conflicts := preview.Counts["imported"], preview.Counts["conflict"]
	fmt.Fprintln(o.Out)
	if count == 0 && conflicts == 0 {
		o.info("Nothing to migrate from OpenClaw.")
	} else {
		title := fmt.Sprintf("%d item(s) would be imported", count)
		if count == 0 {
			title = fmt.Sprintf("%d conflict(s), nothing would be imported", conflicts)
		}
		o.header("Migration Preview — " + title)
		o.info("No changes have been made yet. Review the list below:")
	}
	preview.printClaw()
	if o.DryRun {
		fmt.Fprintln(o.Out)
		o.info("To execute the migration, run without --dry-run:")
		o.info("  hermes import-agent openclaw --preset " + o.Preset)
		return 0
	}
	if preview.Counts["error"] > 0 {
		return 1
	}
	if count == 0 && conflicts == 0 {
		return 0
	}
	if conflicts > 0 && !o.Overwrite {
		fmt.Fprintln(o.Out)
		o.problem(fmt.Sprintf("Plan has %d conflict(s). Refusing to apply.", conflicts))
		o.info("Each conflict is an item whose target already exists in " + o.Display + "/. Re-run with --overwrite to replace conflicting targets (item-level backups are written to the migration report directory).")
		o.info("Or re-run with --dry-run to review the full plan.")
		return 1
	}
	fmt.Fprintln(o.Out)
	if !o.Yes {
		if !o.Interactive || o.In == nil {
			o.info("Non-interactive session — preview only.")
			o.info("To execute, re-run with: hermes import-agent openclaw --yes")
			return 0
		}
		fmt.Fprint(o.Out, "  Proceed with migration? [Y/n] ")
		ans, e := bufio.NewReader(o.In).ReadString('\n')
		if e != nil && ans == "" || !slices.Contains([]string{"", "yes", "y"}, strings.ToLower(strings.TrimSpace(ans))) {
			o.info("Migration cancelled.")
			return 0
		}
	}
	if !o.NoBackup {
		path, size, e := backup.PreMigration(o.Home)
		if e != nil {
			o.problem("Could not create pre-migration backup: " + e.Error())
			return 1
		}
		if path != "" {
			fmt.Fprintln(o.Out)
			o.success("Pre-migration backup: " + path + " (" + size + ")")
			o.info("Restore with: hermes import " + filepath.Base(path))
		}
	}
	applied := o.clawPlan(true)
	applied.printClaw()
	if applied.Counts["error"] > 0 {
		return 1
	}
	return 0
}

func (c *claw) printClaw() {
	title, label, summary := "Migration Results", "✓ Migrated", "migrated"
	if !c.execute {
		title, label, summary = "Dry Run Results", "✓ Would migrate", "would migrate"
	}
	fmt.Fprintln(c.Out)
	c.header(title)
	if !c.execute {
		c.info("No files were modified. This is a preview of what would happen.")
	}
	fmt.Fprintln(c.Out)
	var totals []string
	for _, g := range [][4]string{
		{"imported", label, config.ColorGreen, summary},
		{"conflict", "⚠ Conflicts (skipped — use --overwrite to force)", config.ColorYellow, "conflict(s)"},
		{"skipped", "─ Skipped", config.ColorDim, "skipped"},
		{"error", "✗ Errors", config.ColorRed, "error(s)"},
	} {
		n := c.Counts[g[0]]
		if n == 0 {
			continue
		}
		totals = append(totals, fmt.Sprintf("%d %s", n, g[3]))
		if c.FromSetup && g[0] == "skipped" {
			c.info(fmt.Sprintf("%d skipped", n))
			continue
		}
		c.line("  "+g[1]+":", g[2])
		for _, it := range c.Items {
			if it.Status != g[0] {
				continue
			}
			tail := " " + it.Reason
			if g[0] == "imported" {
				tail = "→ " + strings.ReplaceAll(it.Destination, c.UserHome, "~")
			}
			fmt.Fprintf(c.Out, "      %-22s %s\n", it.Kind, tail)
		}
		fmt.Fprintln(c.Out)
	}
	if len(totals) > 0 {
		c.info("Summary: " + strings.Join(totals, ", "))
	} else {
		c.info("Nothing to migrate.")
	}
	if c.execute {
		c.info("Full report saved to: " + filepath.Join(c.Home, c.output))
	}
}

func (o Options) clawPlan(execute bool) *claw {
	c := &claw{importer: importer{Options: o, execute: execute}, updates: map[string]string{}, timestamp: time.Now().Format("20060102T150405")}
	c.output = filepath.Join("migration", "openclaw", c.timestamp)
	if execute {
		base := c.output
		for i := 2; dir(filepath.Join(o.Home, c.output)); i++ {
			c.output = fmt.Sprintf("%s-%d", base, i)
		}
		if _, err := target(o.Home, c.output); err != nil {
			c.record("report", "", "error", err.Error())
			return c
		}
	}
	var e error
	c.src = c.mapping("source", "openclaw.json", false)
	if len(c.src) == 0 && regular(filepath.Join(c.Source, "openclaw.json")) && c.Counts["error"] > 0 {
		return c
	}
	c.cfg, e = configMap(c.Home)
	if e != nil {
		c.record("config", "", "error", e.Error())
		return c
	}
	c.rawConfig, _ = read(filepath.Join(c.Home, "config.yaml"))
	c.rawEnv, e = read(filepath.Join(c.Home, ".env"))
	if e != nil && !os.IsNotExist(e) {
		c.record("env", "", "error", e.Error())
		return c
	}
	c.original = parseEnv(c.rawEnv)
	if o.MigrateSecrets {
		raw, _ := read(filepath.Join(o.Source, ".env"))
		c.env = parseEnv(raw)
	}
	c.workspace = str(at(c.src, "agents.defaults.workspace"))
	if strings.HasPrefix(c.workspace, "~/") {
		c.workspace = filepath.Join(o.UserHome, c.workspace[2:])
	}
	if !filepath.IsAbs(c.workspace) {
		c.workspace = ""
	}
	c.migrateFiles()
	c.migrateConfig()
	c.migrateEnvironment()
	c.archive()
	if execute {
		if c.Counts["error"] == 0 && (c.Overwrite || c.Counts["conflict"] == 0) {
			if err := c.publishConfig(); err != nil {
				c.record("config", "", "error", err.Error())
			}
		}
		if e := c.saveReport(); e != nil {
			c.record("report", "", "error", e.Error())
		}
	}
	return c
}

func (c *claw) candidate(name string) string {
	bases := []string{"workspace", "workspace-main", "workspace-assistant", "workspace.default"}
	for _, dir := range bases {
		p, e := target(c.Source, filepath.Join(dir, name))
		if e == nil {
			if _, err := os.Lstat(p); err == nil {
				return p
			}
		}
	}
	if c.workspace != "" {
		rel, e := filepath.Rel(c.UserHome, c.workspace)
		if e == nil && filepath.IsLocal(rel) && rel != "." {
			if p, err := target(c.UserHome, filepath.Join(rel, name)); err == nil {
				if _, e := os.Lstat(p); e == nil {
					return p
				}
			}
		}
	}
	return ""
}
func (c *claw) backupFile(root, rel string) error {
	if !regular(filepath.Join(root, rel)) {
		return nil
	}
	b, e := read(filepath.Join(root, rel))
	if e != nil {
		return e
	}
	return write(c.Home, filepath.Join(c.output, "backups", rel), b)
}

func (c *claw) copyText(name, kind, root string) {
	src := c.candidate(name)
	if src == "" {
		reason := "Source file not found"
		if kind == "soul" {
			reason = "No OpenClaw SOUL.md found"
		}
		c.skip(kind, reason)
		return
	}
	if root == "" {
		c.skip(kind, "No workspace target was provided")
		return
	}
	data, e := read(src)
	if e != nil {
		c.record(kind, "", "error", e.Error())
		return
	}
	rendered := rebrand(string(data))
	dest, e := target(root, name)
	if e != nil {
		c.record(kind, "", "error", e.Error())
		return
	}
	if regular(dest) {
		raw, e := read(dest)
		if e != nil {
			c.record(kind, "", "error", e.Error())
			return
		}
		if string(raw) == rendered {
			c.skip(kind, "Target already matches source")
			return
		}
		if !c.Overwrite && !(name == "SOUL.md" && strings.TrimSpace(string(raw)) == strings.TrimSpace(home.DefaultSoulMD())) {
			c.record(kind, dest, "conflict", "Target exists and overwrite is disabled")
			return
		}
	}
	c.apply(kind, dest, func() error {
		if e := c.backupFile(root, name); e != nil {
			return e
		}
		return write(root, name, []byte(rendered))
	})
}

func (c *claw) migrateFiles() {
	c.copyText("SOUL.md", "soul", c.Home)
	c.copyText("AGENTS.md", "workspace-agents", c.WorkspaceTarget)
	for _, pair := range [][2]string{{"memory", "MEMORY.md"}, {"user-profile", "USER.md"}, {"daily-memory", "MEMORY.md"}} {
		kind, name := pair[0], pair[1]
		files := []string{c.candidate(name)}
		if kind == "daily-memory" {
			root := c.candidate("memory")
			if root == "" {
				c.skip(kind, "No workspace/memory/ directory found")
				continue
			}
			files = markdownFiles(root, false)
		} else if files[0] == "" {
			c.skip(kind, "Source file not found")
			continue
		}
		var incoming []string
		for _, p := range files {
			data, e := read(p)
			if e != nil {
				c.record(kind, "", "error", e.Error())
				continue
			}
			for _, s := range entries(string(data)) {
				incoming = append(incoming, rebrand(s))
			}
		}
		if len(incoming) == 0 {
			c.skip(kind, "No importable entries found")
			continue
		}
		c.mergeMemory(kind, name, incoming)
	}
	var roots []string
	if p := c.candidate("skills"); p != "" {
		roots = append(roots, p)
	}
	for _, p := range []string{"skills", "workspace/.agents/skills", "workspace.default/.agents/skills"} {
		if path, e := target(c.Source, p); e == nil && dir(path) {
			roots = append(roots, path)
		}
	}
	if p, e := target(c.UserHome, ".agents/skills"); e == nil && dir(p) {
		roots = append(roots, p)
	}
	if len(roots) == 0 {
		c.skip("skills", "No OpenClaw skills directory found")
	}
	seen := map[string]bool{}
	for _, root := range roots {
		for _, src := range skillDirs(root, false) {
			name := filepath.Base(src)
			rel := filepath.Join("skills", "openclaw-imports", name)
			dest, e := target(c.Home, rel)
			if e != nil {
				c.record("skill", "", "error", e.Error())
				continue
			}
			if dir(dest) || seen[dest] {
				switch c.SkillConflict {
				case "rename":
					base := dest + "-imported"
					dest = base
					for i := 2; dir(dest) || seen[dest]; i++ {
						dest = fmt.Sprintf("%s-%d", base, i)
					}
				case "overwrite":
				default:
					c.record("skill", dest, "conflict", "Destination skill already exists")
					continue
				}
			}
			seen[dest] = true
			c.apply("skill", dest, func() error {
				if dir(dest) {
					if err := installSkill(dest, filepath.Join(c.Home, c.output, "backups", rel)); err != nil {
						return err
					}
				}
				return installSkill(src, dest)
			})
		}
	}
	if src := c.candidate("tts"); src != "" && dir(src) {
		_ = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && slices.Contains([]string{".venv", "generated", "__pycache__"}, d.Name()) {
				return filepath.SkipDir
			}
			if !d.Type().IsRegular() || secretFile(d.Name()) {
				return nil
			}
			rel, _ := filepath.Rel(src, p)
			dest := filepath.Join("tts", rel)
			if regular(filepath.Join(c.Home, dest)) && !c.Overwrite {
				c.record("tts-assets", dest, "conflict", "Target exists and overwrite is disabled")
				return nil
			}
			c.apply("tts-assets", filepath.Join(c.Home, dest), func() error {
				if e := c.backupFile(c.Home, dest); e != nil {
					return e
				}
				raw, e := read(p)
				if e != nil {
					return e
				}
				return write(c.Home, dest, raw)
			})
			return nil
		})
	} else {
		c.skip("tts-assets", "Source directory not found")
	}
}

func (c *claw) saveReport() error {
	var rows []obj
	summary := obj{"migrated": 0, "skipped": 0, "conflict": 0, "error": 0, "archived": 0}
	var notes strings.Builder
	notes.WriteString("# OpenClaw migration\n\n")
	for _, it := range c.Items {
		status := it.Status
		if status == "imported" {
			status = "migrated"
		}
		summary[status] = summary[status].(int) + 1
		rows = append(rows, obj{"kind": it.Kind, "destination": it.Destination, "status": status, "reason": it.Reason})
		fmt.Fprintf(&notes, "- %s (%s) %s %s\n", it.Kind, status, it.Destination, it.Reason)
	}
	data := obj{"timestamp": c.timestamp, "mode": "execute", "source_root": c.Source, "target_root": c.Home, "preset": c.Preset, "output_dir": filepath.Join(c.Home, c.output), "items": rows, "summary": summary, "migrate_secrets": c.MigrateSecrets, "overwrite": c.Overwrite}
	raw, e := json.MarshalIndent(data, "", "  ")
	if e != nil {
		return e
	}
	if e = write(c.Home, filepath.Join(c.output, "report.json"), raw); e != nil {
		return e
	}
	return write(c.Home, filepath.Join(c.output, "MIGRATION_NOTES.md"), []byte(notes.String()))
}

func (c *claw) publishConfig() error {
	old, _ := configMap(c.Home)
	if !reflect.DeepEqual(old, c.cfg) {
		current, _ := read(filepath.Join(c.Home, "config.yaml"))
		if string(current) != string(c.rawConfig) {
			return errors.New("config.yaml changed during import")
		}
		b, e := backup.RenderConfigDocument(c.rawConfig, c.cfg)
		if e != nil {
			return e
		}
		if e = c.backupFile(c.Home, "config.yaml"); e != nil {
			return e
		}
		if e = write(c.Home, "config.yaml", b); e != nil {
			return e
		}
	}
	if len(c.updates) > 0 {
		current, _ := read(filepath.Join(c.Home, ".env"))
		if string(current) != string(c.rawEnv) {
			return errors.New(".env changed during import")
		}
		if e := c.backupFile(c.Home, ".env"); e != nil {
			return e
		}
		if e := write(c.Home, ".env", applyEnv(c.rawEnv, c.updates)); e != nil {
			return e
		}
	}
	return nil
}
