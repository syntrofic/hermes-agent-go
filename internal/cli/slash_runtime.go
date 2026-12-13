package cli

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/argparse"
	"github.com/syntrofic/hermes-agent-go/internal/billing"
	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/gateway"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/modelpicker"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/slash"
	"github.com/syntrofic/hermes-agent-go/internal/voice"
	"github.com/syntrofic/hermes-agent-go/internal/worktree"
)

// slashRuntimeCommand keeps classic slash mutations on the same backends as
// the standalone CLI commands. The slash package only decides whether a host
// callback is available.
func slashRuntimeCommand(c *Ctx, env *slash.Env, command, args string) slash.Result {
	args = strings.TrimSpace(args)
	run := func(handler Handler, values argparse.Namespace) slash.Result {
		ns := make(argparse.Namespace, len(values))
		for key, value := range values {
			ns[key] = value
		}
		var out, errOut bytes.Buffer
		code := handler(&Ctx{Args: ns, Argv: []string{command, args}, Stdin: c.Stdin, Stdout: &out, Stderr: &errOut})
		return captureSlashResult(code, out.String(), errOut.String())
	}
	switch command {
	case "tools":
		parts, err := procShlex(args)
		if err != nil {
			return slashText("Error: " + err.Error())
		}
		if len(parts) == 0 || parts[0] != "list" && parts[0] != "enable" && parts[0] != "disable" {
			return slashText("Usage: /tools [list|enable|disable <name> [name ...]]")
		}
		if len(parts) == 1 {
			return run(cmdToolsListEnableDisable, argparse.Namespace{"tools_action": parts[0], "platform": "cli"})
		}
		verb := "Disabling"
		if parts[0] == "enable" {
			verb = "Enabling"
		}
		fmt.Fprintf(c.Stdout, "  %s %s...\n", verb, strings.Join(parts[1:], ", "))
		result := run(cmdToolsListEnableDisable, argparse.Namespace{"tools_action": parts[0], "platform": "cli", "names": stringsToAny(parts[1:])})
		if result.Exit {
			return result
		}
		if env.ResetSession != nil {
			if err := env.ResetSession(); err != nil {
				result.Output += "  " + err.Error() + "\n"
				return result
			}
		}
		return result
	case "plugins":
		parts, err := procShlex(args)
		if err != nil {
			return slashText("Error: " + err.Error())
		}
		if len(parts) == 0 {
			return slashText("Usage: /plugins update | /plugins auto-update [on|off]")
		}
		if parts[0] == "update" && len(parts) == 1 {
			return run(cmdPluginsUpdateAll, argparse.Namespace{"yes": true})
		}
		if parts[0] == "auto-update" || parts[0] == "autoupdate" {
			if len(parts) > 2 || len(parts) == 2 && parts[1] != "on" && parts[1] != "off" {
				return slashText("Usage: /plugins auto-update [on|off]")
			}
			state := ""
			if len(parts) == 2 {
				state = parts[1]
			}
			return run(cmdPluginsAutoUpdate, argparse.Namespace{"state": state})
		}
		return slashText("Error: /plugins " + parts[0] + " is not supported by this runtime.")
	case "model":
		return slashSwitchModel(c, env, args)
	case "login":
		return run(cmdAuthUpgrade, argparse.Namespace{})
	case "update":
		return run(cmdUpdate, argparse.Namespace{})
	case "reload":
		if args == "" {
			values := dotenv.ParseFile(filepath.Join(home.Dir(), ".env"))
			updated := 0
			for key, value := range values {
				if old, present := os.LookupEnv(key); !present || old != value {
					updated++
				}
				_ = os.Setenv(key, value)
			}
			return slashText(fmt.Sprintf("  Reloaded .env (%d var(s) updated)\n", updated))
		}
		if strings.EqualFold(args, "mcp") {
			return slashText("  MCP configuration changed. Start a new session to load the updated tools.\n")
		}
		return slashText("  Usage: /reload [mcp|skills]\n")
	case "worktree":
		return slashWorktree(c, env, args)
	case "palette":
		if !stdinIsTTY(c.Stdin) || !stdoutIsTTY(c.Stdout) {
			return slashText("  Command palette requires an interactive terminal.\n")
		}
		return slashPalette(c, args)
	case "platforms":
		if args != "" && !strings.EqualFold(args, "list") {
			return slashText("  Platform pause/resume runs in messaging chats, not in the CLI — nothing was sent.\n")
		}
		var out strings.Builder
		out.WriteString("\nConnected messaging platforms\n\n")
		out.WriteString("  Platform configuration\n  " + strings.Repeat("-", 55) + "\n")
		for _, row := range gateway.ConfiguredPlatforms() {
			status := "not configured"
			if row.Configured {
				status = "enabled"
			}
			fmt.Fprintf(&out, "    %s %-12s %s\n", map[bool]string{true: "✓", false: "○"}[row.Configured], row.Label, status)
		}
		out.WriteString("\n  Conversations persist across restarts.\n")
		out.WriteString("  To start the gateway, run: hermes gateway\n\n")
		fmt.Fprintf(&out, "  Config file: %s\n\n", home.ConfigPath())
		return slashText(out.String())
	case "billing":
		if args == "" || strings.EqualFold(args, "topup") {
			state := billing.BuildState()
			if !state.LoggedIn {
				return slashText("  💳 Not logged into Nous Portal.\n  Run `hermes portal` to log in, then /billing topup.\n")
			}
			return slashText(fmt.Sprintf("  💳 Balance: %s\n", billing.FormatMoney(state.BalanceUSD)))
		}
		return slashText("  Usage: /billing [topup|upgrade]\n")
	case "voice":
		return slashVoice(env, args)
	case "steer":
		if !env.AgentRunning {
			env.Queue = append(env.Queue, args)
			return slashText("  " + strings.ReplaceAll("No agent running; queued as next turn: {preview}", "{preview}", slashPreview(args)) + "\n")
		}
		env.Queue = append(env.Queue, args)
		return slashText("  ⏩ Steer queued — arrives after the next tool call: " + slashPreview(args) + "\n")
	case "refine":
		return slashText("  Refine is not available in the classic line loop.\n")
	case "review":
		return slashText("  Review requires an interactive classic REPL.\n")
	case "moa":
		return slashText("  Usage: /moa <prompt>  (runs one prompt through the default MoA preset, then restores your model; pick a preset from the model picker to switch for the session)\n")
	case "goal", "loop", "suggestions", "blueprint":
		return slashText("Error: /" + command + " is not available in the classic line loop.\n")
	}
	return slashText("Error: /" + command + " is not available in this execution context.\n")
}

func captureSlashResult(code int, stdout, stderr string) slash.Result {
	if stdout != "" {
		if !strings.HasSuffix(stdout, "\n") {
			stdout += "\n"
		}
	}
	if stderr != "" {
		stdout += stderr
		if !strings.HasSuffix(stdout, "\n") {
			stdout += "\n"
		}
	}
	return slash.Result{Output: stdout, Exit: code != 0}
}

func procShlex(input string) ([]string, error) {
	return proc.ShlexSplit(input)
}

func stringsToAny(input []string) []any {
	out := make([]any, len(input))
	for i := range input {
		out[i] = input[i]
	}
	return out
}

func slashSwitchModel(c *Ctx, env *slash.Env, raw string) slash.Result {
	parts, err := procShlex(raw)
	if err != nil {
		return slashText("  ✗ " + err.Error() + "\n")
	}
	once, session, global := false, false, false
	providerName, modelName, baseURL := "", "", ""
	for i := 0; i < len(parts); i++ {
		switch parts[i] {
		case "--once":
			once = true
		case "--session":
			session = true
		case "--global":
			global = true
		case "--provider":
			i++
			if i >= len(parts) {
				return slashText("  ✗ --provider requires a value\n")
			}
			providerName = parts[i]
		default:
			if strings.HasPrefix(parts[i], "--provider=") {
				providerName = strings.TrimPrefix(parts[i], "--provider=")
			} else if modelName == "" {
				modelName = parts[i]
			} else {
				return slashText("  ✗ Unexpected argument: " + parts[i] + "\n")
			}
		}
	}
	if once && global {
		return slashText("  ✗ --once and --global cannot be combined.\n")
	}
	if once && modelName == "" && providerName == "" {
		return slashText("  ✗ --once requires a model or --provider.\n")
	}
	if modelName == "" && providerName == "" {
		return slashText("Usage: /model <name> [--session|--once|--global] [--provider <slug>]\n")
	}
	if providerName == "" {
		providerName = env.Provider
	}
	if modelName == "" {
		modelName = env.Model
	}
	inv, err := modelpicker.Load(home.Dir(), modelpicker.Options{Provider: env.Provider, Model: env.Model, BaseURL: env.BaseURL})
	if err != nil {
		return slashText("  ✗ " + err.Error() + "\n")
	}
	route, err := inv.MainSelection(providerName, modelName, firstNonEmpty(baseURL, env.BaseURL), false)
	if err != nil {
		return slashText("  ✗ " + err.Error() + "\n")
	}
	env.Model, env.Provider, env.BaseURL = route.Model, route.Provider, route.BaseURL
	c.Args["model"], c.Args["provider"], c.Args["base_url"] = route.Model, route.Provider, route.BaseURL
	if env.SetModelRuntime != nil {
		env.SetModelRuntime(slash.ModelRuntime{Model: route.Model, Provider: route.Provider, BaseURL: route.BaseURL, APIMode: route.APIMode}, once)
	}
	if global {
		cfg, err := config.LoadUser(home.ConfigPath())
		if err != nil {
			return slashText("  ✗ " + err.Error() + "\n")
		}
		route.Apply(cfg)
		if err := config.SaveConfig(home.ConfigPath(), cfg); err != nil {
			return slashText("  ✗ " + err.Error() + "\n")
		}
		return slashText(fmt.Sprintf("  ✓ Model switched: %s\n    Saved to config.yaml (--global)\n", route.Model))
	}
	suffix := "    (session only — add --global to persist)\n"
	if once {
		suffix = "    (next turn only — restores after one response)\n"
	}
	_ = session
	return slashText(fmt.Sprintf("  ✓ Model switched: %s\n%s", route.Model, suffix))
}

func slashWorktree(c *Ctx, env *slash.Env, args string) slash.Result {
	parts, err := procShlex(args)
	if err != nil {
		return slashText("  " + err.Error() + "\n")
	}
	if len(parts) == 0 {
		return slashText("  No active worktree for this session.\n  /worktree new [name] — create one and move this session into it\n  /worktree prune      — reclaim stale trees and merged branches\n")
	}
	action := strings.ToLower(parts[0])
	repo := worktree.New("", home.Dir())
	if repo.Root == "" {
		if action == "new" || action == "add" || action == "create" {
			return slashText("  ❌ /worktree new requires being inside a git repository.\n")
		}
		return slashText("  Not inside a git repository.\n")
	}
	switch action {
	case "list", "ls":
		cmd := exec.Command("git", "worktree", "list")
		cmd.Dir = repo.Root
		output, err := cmd.Output()
		if err != nil {
			return slashText("  Could not list worktrees.\n")
		}
		var out strings.Builder
		for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
			if line != "" {
				out.WriteString("  " + line + "\n")
			}
		}
		return slashText(out.String())
	case "prune", "gc", "clean":
		dryRun := false
		for _, arg := range parts[1:] {
			if arg == "--dry-run" {
				dryRun = true
			}
		}
		result := repo.Prune(worktree.Options{DryRun: dryRun})
		word := "done"
		if dryRun {
			word = "planned"
		}
		line := fmt.Sprintf("  %d action(s) %s.\n", len(result.Actions), word)
		if len(result.Actions) == 0 {
			line = "  Nothing to reclaim — remaining trees/branches carry real work.\n"
		}
		if len(result.Preserved) > 0 {
			line += fmt.Sprintf("  Preserved %d tree(s) with real work:\n", len(result.Preserved))
			for _, tree := range result.Preserved {
				line += fmt.Sprintf("    %s: %s\n", tree.Name, tree.Reason)
			}
		}
		return slashText(line)
	case "new", "add", "create":
		name := strings.Join(parts[1:], " ")
		created, err := createSlashWorktree(c, repo.Root, name)
		if err != nil {
			return slashText("  " + err.Error() + "\n")
		}
		env.WorkingDir = created.Path
		if env.SetWorkingDirectory != nil {
			env.SetWorkingDirectory(created.Path)
		}
		return slashText(fmt.Sprintf("  ✅ Worktree ready: %s\n  Branch: %s\n  Terminal and file tools now operate in the worktree.\n", created.Path, created.Branch))
	default:
		return slashText(fmt.Sprintf("  Unknown /worktree subcommand: %s\n  Usage: /worktree [new [name] | list]\n", action))
	}
}

type slashWorktreeResult struct{ Path, Branch string }

func createSlashWorktree(c *Ctx, root, requested string) (slashWorktreeResult, error) {
	name := strings.TrimSpace(requested)
	if name == "" {
		name = fmt.Sprintf("hermes-%d", os.Getpid())
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return slashWorktreeResult{}, fmt.Errorf("invalid worktree name: %s", name)
		}
	}
	branch := "hermes/" + name
	path := filepath.Join(root, ".worktrees", name)
	if _, err := os.Stat(path); err == nil {
		return slashWorktreeResult{}, fmt.Errorf("worktree already exists: %s", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return slashWorktreeResult{}, err
	}
	cmd := exec.Command("git", "worktree", "add", "-b", branch, path)
	cmd.Dir = root
	cmd.Stdin, cmd.Stdout, cmd.Stderr = c.Stdin, c.Stdout, c.Stderr
	if err := cmd.Run(); err != nil {
		return slashWorktreeResult{}, fmt.Errorf("could not create worktree: %w", err)
	}
	return slashWorktreeResult{Path: path, Branch: branch}, nil
}

func slashVoice(env *slash.Env, action string) slash.Result {
	switch action {
	case "off":
		env.VoiceMode, env.VoiceTTS = false, false
		return slashText("  Voice mode disabled.\n")
	case "on":
		if env.VoiceMode {
			return slashText("  Voice mode is already enabled.\n")
		}
		settings := voice.LoadSettings(home.Dir())
		if len(settings.Capture) == 0 || !settings.STT.Available() {
			return slashText("  Voice mode requirements not met:\n    " + settings.STT.Detail() + "\n")
		}
		env.VoiceMode = true
		cfg, _ := config.Load(home.ConfigPath())
		env.VoiceTTS = voice.Truthy(configValue(cfg, "voice", "auto_tts"), false)
		suffix := ""
		if env.VoiceTTS {
			suffix = " (TTS enabled)"
		}
		key := voice.FormatRecordKeyForStatus(env.VoiceRecordKey)
		return slashText(fmt.Sprintf("  Voice mode enabled%s\n  %s to start/stop recording\n  /voice tts  to toggle speech output\n  /voice off  to disable voice mode\n", suffix, key))
	case "tts":
		if !env.VoiceMode {
			return slashText("  Enable voice mode first: /voice on\n")
		}
		env.VoiceTTS = !env.VoiceTTS
		status := "disabled"
		if env.VoiceTTS {
			status = "enabled"
		}
		return slashText("  Voice TTS " + status + ".\n")
	}
	return slashText("Usage: /voice [on|off|tts|status]\n")
}

func configValue(cfg *configMapAlias, keys ...string) any {
	value, _ := config.GetNested(cfg, keys)
	return value
}

type configMapAlias = pyval.Map

func slashPreview(value string) string {
	if len(value) > 80 {
		return value[:80] + "..."
	}
	return value
}

// slashPalette is the line-loop fallback for the interactive classic REPL's
// Ctrl+P palette. Selecting a command inserts it into the input buffer in the
// full editor, so this path prints the exact command for the next input line.
func slashPalette(c *Ctx, query string) slash.Result {
	type entry struct{ command, category, description string }
	entries := make([]entry, 0)
	for _, command := range slash.Registry() {
		if command.GatewayOnly {
			continue
		}
		entries = append(entries, entry{"/" + command.Name, command.Category, command.Description})
		for _, alias := range command.Aliases {
			entries = append(entries, entry{"/" + alias, command.Category, command.Description})
		}
	}
	for command, description := range envSkills(c) {
		entries = append(entries, entry{command, "Skill", description})
	}
	query = strings.ToLower(strings.TrimSpace(query))
	visible := make([]entry, 0, len(entries))
	for _, row := range entries {
		name := strings.ToLower(strings.TrimPrefix(row.command, "/"))
		if query == "" || strings.Contains(name, strings.TrimPrefix(query, "/")) || strings.Contains(strings.ToLower(row.description), query) {
			visible = append(visible, row)
		}
	}
	if len(visible) == 0 {
		return slashText("  ⚙ Command Palette\n  (no matching commands)\n")
	}
	var out strings.Builder
	out.WriteString("  ⚙ Command Palette\n")
	for i, row := range visible {
		out.WriteString(fmt.Sprintf("  %3d. %-24s %s\n", i+1, row.command, row.description))
	}
	out.WriteString("  Select a command number, or press Enter to cancel: ")
	if _, err := io.WriteString(c.Stdout, out.String()); err != nil {
		return slashText("")
	}
	line, err := bufio.NewReader(c.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return slashText("Cancelled.\n")
	}
	choice := strings.TrimSpace(line)
	if choice == "" {
		return slashText("Cancelled.\n")
	}
	index, err := strconv.Atoi(choice)
	if err != nil || index < 1 || index > len(visible) {
		return slashText("Cancelled.\n")
	}
	return slashText(visible[index-1].command + " \n")
}

func envSkills(c *Ctx) map[string]string {
	env := buildSlashEnv(c)
	return env.Skills
}
