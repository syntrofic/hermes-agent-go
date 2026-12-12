package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/agentimport"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

// The catalog command exists only while the importing profile has enabled
// agent-importers. Reading the manifest never evaluates foreign plugin code.
func importAgentAvailable(root string) bool {
	entry := plugins.FindUser(root, agentImportersPlugin)
	if entry == nil {
		return false
	}
	sel, err := plugins.ReadSelection(root)
	return err == nil && plugins.Status(*entry, sel.Enabled, sel.Disabled, nil, filepath.Join(root, "plugins")) == "enabled"
}

func importAgentPluginCommand(argv []string, stdout, stderr io.Writer) (int, bool) {
	if len(argv) == 0 || argv[0] != "import-agent" || !importAgentAvailable(home.Dir()) {
		return 0, false
	}
	in := runStdin
	if in == nil {
		in = os.Stdin
	}
	return runImportAgent(&Ctx{Argv: argv, Stdin: in, Stdout: stdout, Stderr: stderr}, home.Dir(), argv[1:]), true
}

func runImportAgent(c *Ctx, root string, argv []string) int {
	o := agentimport.Options{Home: root, Display: home.Display(), UserHome: userHome(), In: c.Stdin, Out: c.Stdout}
	if file, ok := c.Stdin.(*os.File); ok {
		o.Interactive = isTTY(file) && !setupNoninteractive()
	}
	usage := "usage: hermes import-agent [-h] [--source SOURCE] [--dry-run] [--overwrite] [-y] [--sync] [--activate-routines] [--bot NAME] [--migrate-secrets] [{openclaw,claude-code,codex,cursor,grok-bot,openbot}]"
	bad := func(reason string) int {
		fmt.Fprintf(c.Stderr, "%s\nhermes import-agent: error: %s\n", usage, reason)
		return 2
	}
	for i := 0; i < len(argv); i++ {
		token, value, equals := strings.Cut(argv[i], "=")
		if equals && !slices.Contains([]string{"--source", "--bot", "--preset", "--skill-conflict", "--workspace-target"}, token) {
			return bad("unrecognized arguments: " + argv[i])
		}
		switch token {
		case "-h", "--help":
			fmt.Fprintln(c.Stdout, usage)
			return 0
		case "--yes", "-y":
			o.Yes = true
		case "--dry-run":
			o.DryRun = true
		case "--overwrite":
			o.Overwrite = true
		case "--sync":
			o.Sync = true
		case "--from-setup":
			o.FromSetup = true
		case "--activate-routines":
			o.ActivateRoutines = true
		case "--migrate-secrets":
			o.MigrateSecrets = true
		case "--no-backup":
			o.NoBackup = true
		case "--source", "--bot", "--preset", "--skill-conflict", "--workspace-target":
			if !equals {
				i++
				if i == len(argv) || strings.HasPrefix(argv[i], "--") {
					return bad("argument " + token + ": expected one argument")
				}
				value = argv[i]
			}
			switch token {
			case "--source":
				o.Source = expandUser(value)
			case "--preset":
				if value != "full" && value != "user-data" {
					return bad("invalid preset: " + value)
				}
				o.Preset = value
			case "--skill-conflict":
				if !slices.Contains([]string{"skip", "rename", "overwrite"}, value) {
					return bad("invalid skill conflict mode: " + value)
				}
				o.SkillConflict = value
			case "--workspace-target":
				o.WorkspaceTarget = expandUser(value)
				if !filepath.IsAbs(o.WorkspaceTarget) {
					return bad("workspace target must be absolute")
				}
			case "--bot":
				o.Bots = append(o.Bots, value)
			}
		default:
			if o.Agent != "" || !slices.ContainsFunc(importSources, func(s importSource) bool { return s.name == token }) {
				return bad("unrecognized arguments: " + token)
			}
			o.Agent = token
		}
	}
	if !o.Sync && o.Agent == "" {
		var names, commands []string
		for _, m := range detectImportSources() {
			names = append(names, m.src.name)
			commands = append(commands, "hermes import-agent "+m.src.name)
		}
		if len(names) == 0 {
			fmt.Fprintln(c.Stdout, "\n✗ No supported agent setup found (~/.openclaw, ~/.claude, ~/.codex or ~/.cursor).")
			printInfo(c.Stdout, "Specify one explicitly: hermes import-agent claude-code --source /path")
			return 0
		}
		if len(names) > 1 && o.Source == "" {
			fmt.Fprintln(c.Stdout)
			printInfo(c.Stdout, "Multiple agent setups detected: "+strings.Join(names, ", "))
			printInfo(c.Stdout, "Pick one: "+strings.Join(commands, "   or   "))
			return 0
		}
		o.Agent = names[0]
	}
	if o.Agent != "openclaw" && (o.MigrateSecrets || o.NoBackup || o.WorkspaceTarget != "" || o.Preset != "" || o.SkillConflict != "") {
		return bad("the selected flags only apply to OpenClaw")
	}
	if o.Agent != "grok-bot" && o.Agent != "openbot" && (o.ActivateRoutines || len(o.Bots) > 0) {
		return bad("--activate-routines and --bot only apply to Grok Bot and OpenBot")
	}
	return o.Run()
}
