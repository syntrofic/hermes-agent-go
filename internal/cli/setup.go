package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func init() {
	Register("setup", cmdSetup)
	Register("portal", cmdPortalLogin)
	Register("portal login", cmdPortalLogin)
}

func setupManagedSystem() string {
	marker := strings.TrimSpace(os.Getenv("HERMES_MANAGED"))
	if marker == "" {
		data, err := os.ReadFile(filepath.Join(home.Dir(), ".managed"))
		if os.IsNotExist(err) {
			return ""
		}
		marker = strings.TrimSpace(string(data))
	}
	switch marker = strings.ToLower(marker); marker {
	case "brew", "homebrew", "false", "0", "no", "off":
		return ""
	case "", "true", "1", "yes":
		return "nixos"
	}
	return marker
}

func setupNonInteractive(c *Ctx) int {
	fmt.Fprintln(c.Stdout)
	fmt.Fprintln(c.Stdout, config.Color("☤ Hermes Setup — Non-interactive mode", config.ColorCyan, config.ColorBold))
	fmt.Fprintln(c.Stdout)
	for _, line := range []string{
		"Running in a non-interactive environment (no TTY detected).",
		"The interactive wizard cannot be used here.", "",
		"Configure Hermes using environment variables or config commands:",
		"  hermes config set model.provider custom",
		"  hermes config set model.base_url http://localhost:8080/v1",
		"  hermes config set model.default your-model-name", "",
		"Or set OPENROUTER_API_KEY (OpenRouter) / OPENAI_API_KEY (OpenAI) in your environment.",
		"Run 'hermes setup' in an interactive terminal to use the full wizard.", "",
	} {
		if line == "" {
			fmt.Fprintln(c.Stdout)
		} else {
			cliPrintInfo(c.Stdout, line)
		}
	}
	return 0
}

func setupConfirm(c *Ctx, question string, def bool) (bool, bool) {
	hint := " [y/N]: "
	if def {
		hint = " [Y/n]: "
	}
	for {
		input, ok := authInput(c, question+hint)
		if !ok {
			return false, false
		}
		switch strings.ToLower(input) {
		case "":
			return def, true
		case "y", "yes":
			return true, true
		case "n", "no":
			return false, true
		case "q", "cancel":
			return false, false
		}
	}
}

func setupPrompt(c *Ctx, title, def string) (string, bool) {
	if def != "" {
		title += " [" + def + "]"
	}
	line, ok := authInput(c, title+": ")
	if !ok {
		return "", false
	}
	line = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(line, "\x1b[200~", ""), "\x1b[201~", ""))
	if line == "" {
		line = def
	}
	return line, true
}

func setupValue(cfg *pyval.Map, path, def string) string {
	if v, ok := config.GetNested(cfg, strings.Split(path, ".")); ok && v != nil && pyval.Str(v) != "" {
		return pyval.Str(v)
	}
	return def
}

var setupLabels = map[string]string{"model": "Model & Provider", "agent": "Agent Settings", "terminal": "Terminal Backend", "tts": "Text-to-Speech", "tools": "Tools", "gateway": "Messaging Platforms (Gateway)", "telemetry": "Shared Metrics"}

func cmdSetup(c *Ctx) int {
	if manager := setupManagedSystem(); manager != "" {
		fmt.Fprintf(c.Stderr, "Cannot run setup wizard: this Hermes installation is managed by %s.\nUse your package manager to upgrade or reinstall Hermes.\n", manager)
		return 0
	}
	if err := home.EnsureSkeleton(); err != nil {
		return authFailure(c, err)
	}
	path := home.ConfigPath()
	backup := backupConfig(path, "pre-setup")
	if boolArg(c, "reset") {
		reset := pyval.NewMap()
		reset.Set("_config_version", int64(config.LatestVersion()))
		if err := config.SaveConfig(path, reset); err != nil {
			return authFailure(c, err)
		}
		cliPrintSuccess(c.Stdout, "Configuration reset to defaults.")
		if backup != "" {
			cliPrintInfo(c.Stdout, "Previous config backed up to: "+backup)
		}
	}
	if boolArg(c, "non_interactive") || !interactive(c) {
		return setupNonInteractive(c)
	}
	if boolArg(c, "portal") {
		return cmdPortalLogin(c)
	}
	if section := strArg(c, "section"); section != "" {
		return runSetupSection(c, section)
	}
	cfg, err := config.LoadUser(path)
	if err != nil {
		return authFailure(c, err)
	}
	existing := len(localModelOptions(cfg)) > 0
	fmt.Fprintln(c.Stdout, "\n☤ Hermes Setup")
	fmt.Fprintf(c.Stdout, "  Config file:  %s\n  Secrets file: %s\n  Data folder:  %s\n", path, home.EnvPath(), home.Dir())
	quick := boolArg(c, "quick")
	if !existing {
		mode, ok := modelChoice(c, "How do you want to power Hermes?", []string{"Choose a model and provider", "Nous Portal", "Full setup"}, []string{"model", "nous", "full"}, 0, false)
		if !ok {
			return 1
		}
		if mode == "nous" {
			return cmdPortalLogin(c)
		}
		quick = mode == "model"
		if err := config.UpdateUserConfig(path, config.KV{Key: "agent.max_turns", Value: int64(150)}, config.KV{Key: "compression.enabled", Value: true}, config.KV{Key: "compression.threshold", Value: 0.50}); err != nil {
			return authFailure(c, err)
		}
		if _, err := config.RemoveEnvValue("HERMES_MAX_ITERATIONS"); err != nil {
			return authFailure(c, err)
		}
	}
	if existing && quick {
		if rc := setupMissing(c); rc != 0 {
			return rc
		}
	}
	if !existing || !quick {
		if rc := runSetupSection(c, "model"); rc != 0 {
			return rc
		}
	}
	if !quick {
		for _, key := range []string{"terminal", "tools", "gateway", "tts", "telemetry"} {
			yes, ok := setupConfirm(c, "Configure "+setupLabels[key]+"?", false)
			if !ok {
				return 1
			}
			if yes {
				if rc := runSetupSection(c, key); rc != 0 {
					return rc
				}
			}
		}
	}
	if backup != "" {
		cliPrintInfo(c.Stdout, "Previous config backed up to: "+backup)
	}
	cliPrintSuccess(c.Stdout, "Setup complete.")
	return 0
}

func runSetupSection(c *Ctx, key string) int {
	cfg, err := config.LoadForSave(home.ConfigPath())
	if err != nil {
		return authFailure(c, err)
	}
	fmt.Fprintln(c.Stdout, "\n☤ Hermes Setup — "+setupLabels[key])
	var edits []config.KV
	switch key {
	case "model":
		if rc := cmdModel(c); rc != 0 {
			return rc
		}
	case "agent":
		limit, ok := setupPrompt(c, "Max iterations", setupValue(cfg, "agent.max_turns", "90"))
		if !ok {
			return 1
		}
		n, err := strconv.Atoi(limit)
		if err == nil && n > 0 {
			edits = append(edits, config.KV{Key: "agent.max_turns", Value: int64(n)}, config.KV{Key: "max_turns", Delete: true})
		} else {
			cliPrintWarning(c.Stdout, "Invalid number, keeping current value")
		}
		mode, ok := setupPrompt(c, "Tool progress mode (off, new, all, verbose, log)", setupValue(cfg, "display.tool_progress", ""))
		if !ok {
			return 1
		}
		mode = strings.ToLower(mode)
		if slices.Contains([]string{"off", "new", "all", "verbose", "log"}, mode) {
			edits = append(edits, config.KV{Key: "display.tool_progress", Value: mode})
		}
		threshold, ok := setupPrompt(c, "Compression threshold (0.5-0.95)", setupValue(cfg, "compression.threshold", "0.5"))
		if !ok {
			return 1
		}
		edits = append(edits, config.KV{Key: "compression.enabled", Value: true})
		if x, err := strconv.ParseFloat(threshold, 64); err == nil && x >= .5 && x <= .95 {
			edits = append(edits, config.KV{Key: "compression.threshold", Value: x})
		}
		if err := config.UpdateUserConfig(home.ConfigPath(), edits...); err != nil {
			return authFailure(c, err)
		}
		if n > 0 {
			if _, err := config.RemoveEnvValue("HERMES_MAX_ITERATIONS"); err != nil {
				return authFailure(c, err)
			}
		}
		edits = nil
	case "terminal":
		backends := []string{"local", "docker", "modal", "ssh", "daytona", "vercel_sandbox"}
		backend, ok := modelChoice(c, "Choose terminal backend", backends, backends, max(0, slices.Index(backends, setupValue(cfg, "terminal.backend", "local"))), false)
		if !ok {
			return 1
		}
		edits = append(edits, config.KV{Key: "terminal.backend", Value: backend})
		if backend == "local" {
			if _, ok := config.GetNested(cfg, []string{"terminal", "cwd"}); !ok {
				if dir, err := os.UserHomeDir(); err == nil {
					edits = append(edits, config.KV{Key: "terminal.cwd", Value: dir})
				}
			}
		} else {
			cliPrintInfo(c.Stdout, "This sets the backend selection only. Configure credentials and install the backend separately.")
		}
		if err := config.UpdateUserConfig(home.ConfigPath(), edits...); err != nil {
			return authFailure(c, err)
		}
		if err := config.SaveEnvValue("TERMINAL_ENV", backend); err != nil {
			return authFailure(c, err)
		}
		edits = nil
	case "tts":
		names := []string{"edge", "openai", "elevenlabs", "xai", "minimax", "mistral", "nous", "neutts", "kittentts"}
		selected, ok := modelChoice(c, "Choose TTS provider", names, names, max(0, slices.Index(names, setupValue(cfg, "tts.provider", "edge"))), false)
		if !ok {
			return 1
		}
		edits = append(edits, config.KV{Key: "tts.provider", Value: selected})
		cliPrintInfo(c.Stdout, "This saves the provider selection. Install any voice dependencies and configure the provider credentials separately.")
	case "telemetry":
		on, _ := config.GetNested(cfg, []string{"telemetry", "shared_metrics", "enabled"})
		send, _ := config.GetNested(cfg, []string{"telemetry", "shared_metrics", "send"})
		cliPrintInfo(c.Stdout, "Sharing permits daily reports with a persistent profile ID, machine and version information, feature usage, and timing. This wizard saves your choice locally.")
		consent, ok := setupConfirm(c, "Send shared metrics to Nous?", on == true && send == true)
		if !ok {
			return 1
		}
		if err := config.WriteConfigKeys(home.ConfigPath(), config.KV{Key: "telemetry.shared_metrics.enabled", Value: consent}, config.KV{Key: "telemetry.shared_metrics.send", Value: consent}); err != nil {
			return authFailure(c, err)
		}
	case "tools":
		c.Args["platform"] = "cli"
		c.Args["tools_action"] = "list"
		if rc := cmdToolsListEnableDisable(c); rc != 0 {
			return rc
		}
		line, ok := authInput(c, "Enter enable or disable followed by toolset names (blank to keep): ")
		if !ok {
			return 1
		}
		parts := strings.Fields(line)
		if len(parts) > 0 {
			if len(parts) < 2 || (parts[0] != "enable" && parts[0] != "disable") {
				fmt.Fprintln(c.Stderr, "Expected enable or disable followed by toolset names.")
				return 1
			}
			c.Args["tools_action"] = parts[0]
			c.Args["names"] = parts[1:]
			if rc := cmdToolsListEnableDisable(c); rc != 0 {
				return rc
			}
		}
	case "gateway":
		platforms := []string{"telegram", "discord", "slack"}
		platform, ok := modelChoice(c, "Choose messaging platform", platforms, platforms, 0, false)
		if !ok {
			return 1
		}
		token, err := authSecret(c)
		if err != nil {
			return authFailure(c, err)
		}
		allowed, ok := authInput(c, "Allowed user IDs (comma-separated): ")
		if !ok || allowed == "" {
			fmt.Fprintln(c.Stderr, "No user IDs supplied. No gateway settings changed.")
			return 1
		}
		prefix := strings.ToUpper(platform)
		if err := config.SaveEnvValue(prefix+"_ALLOWED_USERS", allowed); err != nil {
			return authFailure(c, err)
		}
		if err := config.SaveEnvValue(prefix+"_BOT_TOKEN", token); err != nil {
			return authFailure(c, err)
		}
		cliPrintInfo(c.Stdout, "Gateway settings saved locally. No service was started.")
	default:
		return 1
	}
	if len(edits) > 0 {
		if err := config.UpdateUserConfig(home.ConfigPath(), edits...); err != nil {
			return authFailure(c, err)
		}
	}
	cliPrintSuccess(c.Stdout, setupLabels[key]+" configuration complete!")
	return 0
}

func cmdPortalLogin(c *Ctx) int {
	if !interactive(c) {
		fmt.Fprint(c.Stderr, strings.Replace(modelRequiresTTY, "hermes model", "hermes portal", 1))
		return 1
	}
	fmt.Fprintln(c.Stdout, "\n☤ Hermes Setup — Nous Portal (one-shot)")
	store := oauth.DefaultStore()
	state, err := store.ProviderState("nous")
	if err != nil {
		return authFailure(c, err)
	}
	if !holdsNousAccount(state) || authString(state, "access_token") == "" {
		if rc := cmdAuthUpgrade(c); rc != 0 {
			return rc
		}
		state, err = store.ProviderState("nous")
		if err != nil {
			return authFailure(c, err)
		}
	}
	if state == nil || authString(state, "access_token") == "" {
		fmt.Fprintln(c.Stderr, "No usable Nous Portal account.")
		return 1
	}
	cfg, err := config.LoadUser(home.ConfigPath())
	if err != nil {
		return authFailure(c, err)
	}
	def := ""
	if setupValue(cfg, "model.provider", "") == "nous" {
		def = setupValue(cfg, "model.default", "")
	}
	model, ok := setupPrompt(c, "Select a Nous model ID", def)
	if !ok || model == "" {
		return 1
	}
	gateway, ok := setupConfirm(c, "Use the Nous Tool Gateway?", false)
	if !ok {
		return 1
	}
	api := authString(state, "inference_base_url")
	if api == "" {
		api = oauth.DefaultNousInferenceURL
	}
	edits := []config.KV{{Key: "model.provider", Value: "nous"}, {Key: "model.default", Value: model}, {Key: "model.base_url", Value: api}}
	for _, k := range []string{"api_key", "api", "key_env", "api_mode", "headers", "extra_headers", "model"} {
		edits = append(edits, config.KV{Key: "model." + k, Delete: true})
	}
	if gateway {
		for _, key := range []string{"web", "image_gen", "tts", "browser"} {
			edits = append(edits, config.KV{Key: key + ".use_gateway", Value: true})
		}
	}
	if err := config.UpdateUserConfig(home.ConfigPath(), edits...); err != nil {
		return authFailure(c, err)
	}
	if err := store.Update(func(doc *pyval.Map) (bool, error) { doc.Set("active_provider", "nous"); return true, nil }); err != nil {
		return authFailure(c, err)
	}
	cliPrintSuccess(c.Stdout, "Portal setup complete.")
	cliPrintInfo(c.Stdout, "  Run `hermes portal info` to inspect routing.")
	cliPrintInfo(c.Stdout, "  Run `hermes` to start chatting.")
	return 0
}

// Offer only missing credentials. An existing grant or configured custom
// endpoint is left in place by a quick run.
func setupMissing(c *Ctx) int {
	var names []string
	for _, item := range config.OptionalEnvVars() {
		if item.Advanced || len(item.Tools) == 0 {
			continue
		}
		if v, _ := config.GetEnvValuePreferDotenv(item.Name); v != "" {
			continue
		}
		names = append(names, item.Name)
	}
	if len(names) > 0 {
		fmt.Fprintln(c.Stdout, "\nTool API Keys")
		for i, name := range names {
			fmt.Fprintf(c.Stdout, "  %d. %s\n", i+1, name)
		}
		answer, ok := authInput(c, "Which tools would you like to configure? (numbers separated by spaces, blank to skip): ")
		if !ok {
			return 1
		}
		for _, part := range strings.Fields(answer) {
			idx, err := strconv.Atoi(part)
			if err != nil || idx < 1 || idx > len(names) {
				fmt.Fprintln(c.Stderr, "Invalid choice.")
				return 1
			}
			name := names[idx-1]
			cliPrintInfo(c.Stdout, name)
			secret, err := authSecret(c)
			if err != nil {
				continue
			}
			if err := config.SaveEnvValue(name, secret); err != nil {
				return authFailure(c, err)
			}
			cliPrintSuccess(c.Stdout, "Saved "+name)
		}
	}
	if value, _ := config.GetEnvValuePreferDotenv("TELEGRAM_BOT_TOKEN"); value == "" {
		yes, ok := setupConfirm(c, "Configure a messaging platform?", false)
		if !ok {
			return 1
		}
		if yes {
			if rc := runSetupSection(c, "gateway"); rc != 0 {
				return rc
			}
		}
	}
	if fields := config.MissingConfigFields(); len(fields) > 0 {
		cliPrintInfo(c.Stdout, fmt.Sprintf("Adding %d new config option(s) with defaults...", len(fields)))
		if err := config.UpdateUserConfig(home.ConfigPath(), config.KV{Key: "_config_version", Value: int64(config.LatestVersion())}); err != nil {
			return authFailure(c, err)
		}
	}
	return 0
}
