package cli

import (
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/toolsets"
	"golang.org/x/term"
)

func (p toolProvider) ready() bool {
	if p.Managed != "" {
		return toolEnv("TOOL_GATEWAY_USER_TOKEN") != "" || toolHasAuth("nous")
	}
	for _, item := range p.Env {
		if toolEnv(item.Key) == "" {
			return false
		}
	}
	return true
}

func toolReady(key string) bool {
	if key == "vision" {
		for _, name := range []string{"OPENROUTER_API_KEY", "OPENAI_API_KEY", "ANTHROPIC_API_KEY", "GEMINI_API_KEY"} {
			if toolEnv(name) != "" {
				return true
			}
		}
		return false
	}
	cat, ok := toolCatalog.Categories[key]
	if !ok {
		return true
	}
	for _, row := range cat.Providers {
		if row.ready() {
			return true
		}
	}
	return false
}

func needsToolSetup(key string, cfg *pyval.Map) bool {
	switch key {
	case "vision":
		return toolSetting(cfg, "auxiliary", "vision", "provider") == nil && !toolReady(key)
	case "web":
		return toolSetting(cfg, "web", "backend") == nil
	case "browser":
		return toolSetting(cfg, "browser", "cloud_provider") == nil
	case "tts":
		return toolSetting(cfg, "tts", "provider") == nil
	case "computer_use":
		return resolveCUA() == ""
	case "image_gen", "video_gen":
		for _, p := range toolCatalog.Categories[key].Providers {
			if len(p.Env) > 0 && p.ready() || p.Managed != "" && p.active(cfg) {
				return false
			}
		}
		return true
	default:
		return !toolReady(key)
	}
}
func toolReconfigure(c *Ctx, fd int, cfg *pyval.Map, v *toolsets.View) error {
	var names, keys []string
	for _, row := range v.EffectiveConfigurable() {
		key := row[0]
		if _, ok := toolCatalog.Categories[key]; !ok && key != "vision" {
			continue
		}
		visible := toolReady(key)
		if !visible {
			for _, p := range toolsets.Data.PlatformOrder {
				if toolsets.AllowedForPlatform(key, p) && v.PlatformTools(cfg, p, false)[key] {
					visible = true
					break
				}
			}
		}
		if visible {
			names = append(names, row[1])
			keys = append(keys, key)
		}
	}
	if len(names) == 0 {
		cliPrintInfo(c.Stdout, "No configured tools to reconfigure.")
		return nil
	}
	i, ok := toolChoice(c, fd, "  Which tool would you like to reconfigure?", append(names, "Cancel"), len(names))
	if !ok || i >= len(keys) {
		return nil
	}
	if err := chooseToolProvider(c, fd, keys[i], cfg, true); err != nil {
		return err
	}
	return config.SaveConfig(home.ConfigPath(), cfg)
}

func (p toolProvider) route() (string, string, string) { return toolsets.Provider(p).Route() }
func (p toolProvider) active(cfg *pyval.Map) bool {
	section, key, value := p.route()
	if section == "" {
		return false
	}
	if toolSetting(cfg, section, key) != value {
		return false
	}
	if p.Tier != "" && toolSetting(cfg, "web", "provider_tier", p.Web) != p.Tier {
		return false
	}
	if p.Engine == "lightpanda" {
		return toolSetting(cfg, "browser", "engine") == "lightpanda"
	}
	if p.Engine == "auto" && toolSetting(cfg, "browser", "engine") == "lightpanda" {
		return false
	}
	return true
}

func (p toolProvider) apply(cfg *pyval.Map) { toolsets.Provider(p).Apply(cfg) }

func chooseToolProvider(c *Ctx, fd int, key string, cfg *pyval.Map, reconfigure bool) error {
	if key == "vision" {
		return chooseToolVision(c, fd, cfg)
	}
	cat, ok := toolCatalog.Categories[key]
	if !ok {
		return nil
	}
	var providers []toolProvider
	disabled := toolsets.ParseConfigStringList(toolSetting(cfg, "plugins", "disabled"))
	for _, p := range cat.Providers {
		if p.Web != "" && p.Managed == "" && slices.Contains(disabled, "web/"+strings.ReplaceAll(p.Web, "-", "_")) {
			continue
		}
		providers = append(providers, p)
	}
	if len(providers) == 0 {
		return nil
	}
	w := c.Stdout
	title := cat.Title
	if title == "" || reconfigure {
		title = "Choose a provider"
	}
	heading := "- " + title
	if len(providers) == 1 {
		heading = "(" + providers[0].Name + ")"
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, config.Color(fmt.Sprintf("  --- %s %s %s ---", cat.Icon, cat.Name, heading), config.ColorCyan))
	if cat.Note != "" && !reconfigure {
		cliPrintInfo(w, "  "+cat.Note)
	}
	pick := 0
	if len(providers) > 1 {
		var choices []string
		current := -1
		for i, p := range providers {
			label := p.Name
			if p.Badge != "" {
				label += " [" + p.Badge + "]"
			}
			if p.Tag != "" {
				label += " — " + p.Tag
			}
			if p.active(cfg) && current < 0 {
				current = i
				label += " [active]"
			} else if len(p.Env) > 0 && p.ready() {
				label += " [configured]"
			}
			if !reconfigure && p.Managed != "" {
				label += "  ★ via Nous Portal (login on select)"
			}
			choices = append(choices, label)
		}
		if !reconfigure {
			choices = append(choices, "Skip — keep defaults / configure later")
		} else {
			title = "Select provider"
		}
		pick, ok = toolChoice(c, fd, "  "+title+":", choices, max(0, current))
		if !ok || pick >= len(providers) {
			cliPrintInfo(w, "  Skipped "+cat.Name)
			return nil
		}
	}
	p := providers[pick]
	if p.Managed != "" && !p.ready() {
		yes, ok := setupConfirm(c, "Sign in to Nous Portal to use this provider?", false)
		if !ok || !yes || fd < 0 || !toolOAuth(c, "nous") {
			cliPrintWarning(w, "  Nous sign-in is required for this provider.")
			return nil
		}
	}
	p.apply(cfg)
	complete := true
	for _, item := range p.Env {
		if !reconfigure && toolEnv(item.Key) != "" {
			cliPrintSuccess(w, "  "+item.Key+": already configured")
			continue
		}
		if !toolSecret(c, fd, item, reconfigure) {
			complete = false
		}
	}
	if !complete {
		return nil
	}
	if p.PostSetup != "" {
		if err := toolPostSetup(c, p.PostSetup, fd); err != nil {
			return err
		}
	}
	if len(p.Env) == 0 {
		cliPrintSuccess(w, "  "+p.Name+" - no configuration needed!")
	} else if !reconfigure {
		cliPrintSuccess(w, "  "+p.Name+" configured!")
	}
	if p.Managed != "" {
		cliPrintInfo(w, "  Requests for this tool will be billed to your Nous subscription.")
		return nil
	}
	if models := toolCatalog.STT[p.STT]; len(models) > 0 {
		field := "model"
		if p.STT == "elevenlabs" {
			field = "model_id"
		}
		section := toolSection(toolSection(cfg, "stt"), p.STT)
		existing, _ := section.M[field].(string)
		if i, ok := toolChoice(c, fd, "  Select STT model:", models, max(0, slices.Index(models, existing))); ok {
			section.Set(field, models[i])
			cliPrintSuccess(w, "  STT model set to: "+models[i])
		}
	}
	return nil
}

func toolSecret(c *Ctx, fd int, item toolCredential, reconfigure bool) bool {
	if item.URL != "" {
		cliPrintInfo(c.Stdout, "    Get yours at: "+item.URL)
	}
	label := item.Prompt
	if label == "" {
		label = item.Key
	}
	if reconfigure {
		label += " (Enter to keep current)"
	}
	if fd < 0 {
		cliPrintWarning(c.Stdout, "    No interactive terminal for secret input.")
		return false
	}
	fmt.Fprint(c.Stdout, "    "+label+": ")
	data, err := term.ReadPassword(fd)
	fmt.Fprintln(c.Stdout)
	if err != nil {
		return false
	}
	secret := strings.TrimSpace(string(data))
	if secret == "" {
		if reconfigure {
			cliPrintInfo(c.Stdout, "    Kept current")
			return true
		}
		cliPrintWarning(c.Stdout, "    Skipped")
		return false
	}
	if err := config.SaveEnvValue(item.Key, secret); err != nil {
		cliPrintError(c.Stdout, "    Could not save "+item.Key)
		return false
	}
	cliPrintSuccess(c.Stdout, "    Saved")
	return true
}

func chooseToolVision(c *Ctx, fd int, cfg *pyval.Map) error {
	choices := []string{"Auto — use your main model / aggregator fallback (recommended)", "Pick a provider and model", "Custom OpenAI-compatible endpoint — base URL, API key, model", "Skip"}
	pick, ok := toolChoice(c, fd, "  Configure vision backend", choices, 0)
	if !ok || pick == 3 {
		return nil
	}
	var provider, model, base, mode string
	switch pick {
	case 1:
		existing, _ := toolSetting(cfg, "auxiliary", "vision").(*pyval.Map)
		if existing == nil {
			existing = pyval.NewMap()
		}
		row := selectLocalModel(c, localModelOptions(cfg), existing, true)
		if row == nil {
			return nil
		}
		provider, model, base, mode = authString(row, "provider"), authString(row, "model"), authString(row, "base_url"), authString(row, "api_mode")
		if model == "" {
			model = authString(row, "default")
		}
	case 2:
		base, ok = skillPromptLine(c, "    Base URL (blank for OpenAI): ")
		if !ok {
			return nil
		}
		if base == "" {
			base = "https://api.openai.com/v1"
		}
		endpoint, err := url.Parse(base)
		if err != nil || endpoint.Hostname() == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" || (endpoint.Scheme != "http" && endpoint.Scheme != "https") {
			return fmt.Errorf("invalid vision endpoint")
		}
		if !toolSecret(c, fd, toolCredential{Key: "OPENAI_API_KEY", Prompt: "API key"}, false) {
			return nil
		}
		model, ok = skillPromptLine(c, "    Vision model: ")
		if !ok {
			return nil
		}
		if endpoint.Hostname() == "api.openai.com" && model == "" {
			model = "gpt-4o-mini"
		}
		provider = "custom"
	}
	vision := toolSection(toolSection(cfg, "auxiliary"), "vision")
	for _, key := range []string{"provider", "model", "base_url", "api_key", "key_env", "api_key_env", "api_mode"} {
		vision.Delete(key)
	}
	for _, field := range [][2]string{{"provider", provider}, {"model", model}, {"base_url", base}, {"api_mode", mode}} {
		if field[1] != "" {
			vision.Set(field[0], field[1])
		}
	}
	return nil
}
