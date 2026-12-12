package cli

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Official hermes_cli/setup_agent_import.py + hermes_cli/migrate.py (v0.23.6).
func init() {
	Register("migrate", cmdMigrateBare)
	for _, name := range []string{"openclaw", "claude-code", "codex", "cursor", "grok-bot", "openbot"} {
		Register("migrate "+name, func(c *Ctx) int { return cmdMigrateAgent(c, name) })
	}
}

const agentImportersPlugin = "agent-importers"

type importSource struct {
	name, label string
	dirs        []string
	extraArgs   []string
	exports     []string
}

// IMPORT_SOURCES order matches official.
var importSources = []importSource{
	{"openclaw", "OpenClaw", []string{".openclaw", ".clawdbot", ".moltbot"}, []string{"--migrate-secrets"}, nil},
	{"claude-code", "Claude Code", []string{".claude"}, nil, nil},
	{"codex", "Codex CLI", []string{".codex"}, nil, nil},
	{"cursor", "Cursor", []string{".cursor"}, nil, nil},
	{"grok-bot", "Grok Bot", []string{
		"Library/Application Support/Grok Bot", "/Applications/Grok Bot.app", "Applications/Grok Bot.app",
		".config/Grok Bot", "AppData/Roaming/Grok Bot", "AppData/Local/Programs/Grok Bot",
	}, nil, []string{"Downloads/grok-bot-export*"}},
	{"openbot", "OpenBot", []string{
		"Library/Application Support/OpenBot", ".config/OpenBot", "AppData/Roaming/OpenBot", "OpenBot/Agents",
	}, nil, nil},
}

func userHome() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return h
}

func detectImportSources() []struct {
	src  importSource
	path string
} {
	uh := userHome()
	var found []struct {
		src  importSource
		path string
	}
	for _, s := range importSources {
		var hit string
		for _, d := range s.dirs {
			p := d
			if !filepath.IsAbs(d) {
				p = filepath.Join(uh, d)
			}
			if st, err := os.Stat(p); err == nil && st.IsDir() {
				hit = p
				break
			}
		}
		if hit == "" {
			for _, g := range s.exports {
				ms, _ := filepath.Glob(filepath.Join(uh, g))
				sort.Strings(ms)
				for _, p := range ms {
					if st, err := os.Stat(p); err == nil && !st.IsDir() {
						hit = p
						break
					}
				}
				if hit != "" {
					break
				}
			}
		}
		if hit != "" {
			found = append(found, struct {
				src  importSource
				path string
			}{s, hit})
		}
	}
	return found
}

func setupNoninteractive() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("HERMES_NONINTERACTIVE")))
	return v == "1" || v == "true" || v == "yes" || v == "on"
}

func printInfo(w io.Writer, text string) {
	fmt.Fprintln(w, config.Color("  "+text, config.ColorDim))
}

func printWarning(w io.Writer, text string) {
	fmt.Fprintln(w, config.Color("⚠ "+text, config.ColorYellow))
}

func printSetupHeader(w io.Writer, title string, gap bool) {
	if gap {
		fmt.Fprintln(w)
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, config.Color("◆ "+title, config.ColorCyan, config.ColorBold))
}

func setupInfo(w io.Writer, lines ...*string) {
	for _, line := range lines {
		if line == nil {
			fmt.Fprintln(w)
		} else {
			printInfo(w, *line)
		}
	}
}

func cmdMigrateBare(c *Ctx) int {
	if t, ok := c.Args["migrate_type"].(string); ok && t != "" {
		fmt.Fprintln(c.Stderr, "usage: hermes migrate [<agent> | xai [--apply] [--no-backup]]")
		return 2
	}
	found := detectImportSources()
	if len(found) > 0 && !setupNoninteractive() {
		offerAgentImport(c, home.Dir(), false)
		return 0
	}
	msg := "No other agent setup found on this computer. "
	if len(found) > 0 {
		labels := make([]string, len(found))
		for i, f := range found {
			labels[i] = f.src.label
		}
		msg = "Found: " + strings.Join(labels, ", ") + ". "
	}
	names := make([]string, len(importSources))
	for i, s := range importSources {
		names[i] = "hermes migrate " + s.name
	}
	printInfo(c.Stdout, msg+"Import one with: "+strings.Join(names, ", "))
	return 0
}

var agentImportFlags = []struct{ dest, flag string }{
	{"dry_run", "--dry-run"}, {"overwrite", "--overwrite"}, {"yes", "--yes"},
	{"activate_routines", "--activate-routines"}, {"migrate_secrets", "--migrate-secrets"},
}

func cmdMigrateAgent(c *Ctx, sourceName string) int {
	extra := []string{}
	for _, f := range agentImportFlags {
		if v, ok := c.Args[f.dest].(bool); ok && v {
			extra = append(extra, f.flag)
		}
	}
	if src, ok := c.Args["source"].(string); ok && src != "" {
		extra = append(extra, "--source", expandUser(src))
	}
	if bots, ok := c.Args["bot"].([]string); ok {
		for _, b := range bots {
			extra = append(extra, "--bot", b)
		}
	}
	// argparse may store append as []any
	if bots, ok := c.Args["bot"].([]any); ok {
		for _, b := range bots {
			if s, ok := b.(string); ok {
				extra = append(extra, "--bot", s)
			}
		}
	}
	if !ensureAgentImportersPlugin(c, home.Dir()) {
		return 1
	}
	if importChild(c, sourceByName(sourceName), home.Dir(), extra, false) != 0 {
		return 1
	}
	return 0
}

func sourceByName(name string) importSource {
	for _, s := range importSources {
		if s.name == name {
			return s
		}
	}
	return importSource{name: name, label: name}
}

func pluginPresent(name, hermesHome string) bool {
	for _, sub := range []string{
		filepath.Join(hermesHome, "plugins", name),
		filepath.Join(hermesHome, "plugins", strings.ReplaceAll(name, "-", "_")),
	} {
		if st, err := os.Stat(sub); err == nil && st.IsDir() {
			return true
		}
	}
	cfg, err := config.LoadUser(filepath.Join(hermesHome, "config.yaml"))
	if err != nil || cfg == nil {
		return false
	}
	pl, _ := cfg.Get("plugins")
	pm, ok := pl.(*pyval.Map)
	if !ok {
		return false
	}
	if en, ok := pm.Get("enabled"); ok {
		if list, ok := en.([]any); ok {
			for _, x := range list {
				if s, ok := x.(string); ok && s == name {
					return true
				}
			}
		}
	}
	if _, ok := pm.Get(name); ok {
		return true
	}
	return false
}

func ensureAgentImportersPlugin(c *Ctx, hermesHome string) bool {
	present := pluginPresent(agentImportersPlugin, hermesHome)
	if !present {
		printInfo(c.Stdout, "Importing is done by the '"+agentImportersPlugin+"' plugin from the Hermes plugin catalog. Installing it now...")
	}
	code := runPluginsEnsure(c, agentImportersPlugin, present)
	if code == 0 && pluginPresent(agentImportersPlugin, hermesHome) {
		return true
	}
	verb := "installed"
	if present {
		verb = "enabled"
	}
	printWarning(c.Stdout, "The '"+agentImportersPlugin+"' plugin could not be "+verb+", so nothing was imported. Try again later with: hermes plugins "+map[bool]string{true: "enable", false: "install"}[present]+" "+agentImportersPlugin)
	return false
}

// runPluginsEnsure runs `hermes plugins enable|install <name>` in-process via handlers when
// registered, else via a child of the same executable. Returns the exit code (non-zero = failed).
func runPluginsEnsure(c *Ctx, name string, alreadyPresent bool) int {
	path := "plugins install"
	argv := []string{"plugins", "install", name}
	if alreadyPresent {
		path = "plugins enable"
		argv = []string{"plugins", "enable", name}
	}
	if h, ok := handlers[path]; ok {
		sub := &Ctx{Args: map[string]any{"name": name, "plugin": name, "enable": true, "brief": true}, Argv: argv, Stdin: c.Stdin, Stdout: c.Stdout, Stderr: c.Stderr}
		return h(sub)
	}
	exe, err := os.Executable()
	if err != nil {
		return 1
	}
	cmd := exec.Command(exe, argv...)
	cmd.Env = append(os.Environ(), "HERMES_HOME="+home.Dir(), "HERMES_NONINTERACTIVE=1")
	cmd.Stdout, cmd.Stderr, cmd.Stdin = c.Stdout, c.Stderr, c.Stdin
	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode()
		}
		return 1
	}
	return 0
}

func importChild(c *Ctx, source importSource, hermesHome string, extra []string, fromSetup bool) int {
	printSetupHeader(c.Stdout, "Importing from "+source.label, true)
	// The native importer takes the resolved profile directory explicitly, so
	// a sticky active_profile cannot redirect a root import.
	args := []string{source.name}
	if fromSetup {
		args = append(args, source.extraArgs...)
	}
	args = append(args, extra...)
	if fromSetup {
		args = append(args, "--from-setup")
	}
	invoke := func() int {
		if !importAgentAvailable(hermesHome) {
			return 2
		}
		return runImportAgent(c, hermesHome, args)
	}
	code := invoke()
	if code == 2 {
		printInfo(c.Stdout, "Your '"+agentImportersPlugin+"' plugin predates the "+source.label+" importer. Updating it...")
		if h := handlers["plugins update"]; h != nil {
			sub := &Ctx{Args: map[string]any{"name": agentImportersPlugin}, Argv: []string{"plugins", "update", agentImportersPlugin}, Stdin: c.Stdin, Stdout: c.Stdout, Stderr: c.Stderr}
			if h(sub) == 0 {
				code = invoke()
			}
		}
	}
	if code == 2 {
		printWarning(c.Stdout, "The "+source.label+" import did not run. If the error names an invalid choice or unrecognized arguments, update the plugin first: hermes plugins update "+agentImportersPlugin)
	} else if code != 0 {
		printWarning(c.Stdout, "The "+source.label+" import stopped with errors; see the report above.")
	}
	return code
}

func offerAgentImport(c *Ctx, hermesHome string, fromSetup bool) string {
	found := detectImportSources()
	if setupNoninteractive() || len(found) == 0 {
		return ""
	}
	uh := userHome()
	printSetupHeader(c.Stdout, "Coming from another agent?", true)
	parts := make([]string, len(found))
	for i, f := range found {
		disp := strings.Replace(f.path, uh, "~", 1)
		parts[i] = f.src.label + " (" + disp + ")"
	}
	context1 := "Found on this computer: " + strings.Join(parts, ", ") + "."
	context2 := "Hermes can bring over its settings, memories, skills and MCP servers."
	context3 := "You'll see a preview and confirm before anything changes."
	printInfo(c.Stdout, context1)
	printInfo(c.Stdout, context2)
	printInfo(c.Stdout, context3)
	names := ""
	if len(found) <= 2 {
		labs := make([]string, len(found))
		for i, f := range found {
			labs[i] = f.src.label
		}
		names = strings.Join(labs, " or ")
	} else {
		names = "any of them"
	}
	if !promptYesNoDefault(c, "Import your setup from "+names+"?", true) {
		printInfo(c.Stdout, "Skipped. Import later with: hermes plugins install "+agentImportersPlugin+", then hermes import-agent")
		return ""
	}
	picked := found
	if len(found) > 1 {
		// Non-curses fallback: keep all selected (official pre-selects all; cancel keeps pre).
		picked = found
	}
	if !ensureAgentImportersPlugin(c, hermesHome) {
		return ""
	}
	var changed []string
	for _, f := range picked {
		before := snapshotHome(hermesHome)
		importChild(c, f.src, hermesHome, nil, fromSetup)
		if snapshotHome(hermesHome) != before {
			changed = append(changed, f.src.label)
		}
	}
	return strings.Join(changed, ", ")
}

func snapshotHome(hermesHome string) string {
	var b strings.Builder
	for _, n := range []string{"config.yaml", ".env"} {
		raw, err := os.ReadFile(filepath.Join(hermesHome, n))
		if err != nil {
			b.WriteString("nil;")
		} else {
			b.Write(raw)
			b.WriteByte(';')
		}
	}
	return b.String()
}

// promptYesNoDefault: HERMES_NONINTERACTIVE / closed stdin → default; else read a line.
func promptYesNoDefault(c *Ctx, question string, def bool) bool {
	if setupNoninteractive() {
		return def
	}
	hint := " [Y/n] "
	if !def {
		hint = " [y/N] "
	}
	fmt.Fprint(c.Stdout, question+hint)
	if c.Stdin == nil {
		return def
	}
	// best-effort single line
	line := ""
	data, err := io.ReadAll(io.LimitReader(c.Stdin, 256))
	if err != nil && len(data) == 0 {
		return def
	}
	line = strings.TrimSpace(string(data))
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return def
	}
	switch strings.ToLower(line) {
	case "y", "yes":
		return true
	case "n", "no":
		return false
	}
	return def
}
