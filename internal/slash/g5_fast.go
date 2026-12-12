package slash

import (
	"strings"
)

// /fast — hermes_cli/cli_commands_mixin._handle_fast_command (session-scoped by default).

var fastTiers = map[string]struct {
	Tier  string // service_tier value; empty means normal/None
	Saved string // persisted agent.service_tier
}{
	"fast": {"priority", "fast"}, "on": {"priority", "fast"},
	"normal": {"", "normal"}, "off": {"", "normal"},
	"auto": {"auto", "auto"}, "cold": {"cold", "cold"},
	"ultrafast": {"ultrafast", "ultrafast"}, "ultra": {"ultrafast", "ultrafast"},
}

func cmdFast(_, raw string, env *Env) Result {
	if !env.fastAvailable() {
		return textResult("  (._.) /fast is only available for models that support fast mode (OpenAI Priority Processing or Anthropic Fast Mode).")
	}
	usage := "  Usage: /fast [normal|fast|auto|cold|ultrafast|status] [--global]"
	feature := env.fastFeatureName()
	arg, explicitGlobal := splitScopeFlags(commandArg(raw, false))
	arg = strings.ToLower(arg)
	if arg == "" || arg == "status" {
		return lines("  "+feature+": "+serviceTierWord(env.ServiceTier), usage)
	}
	t, ok := fastTiers[arg]
	if !ok {
		return lines("  "+fill(unknownArg, "{arg}", arg), usage)
	}
	if t.Tier == "ultrafast" && !env.ultrafastOffered() {
		model := env.Model
		if model == "" {
			model = "?"
		}
		return lines("  (._.) Ultrafast isn't available for "+model+" on this account or route.", usage)
	}
	env.ServiceTier = t.Tier
	if t.Tier == "ultrafast" {
		feature = "OpenAI Ultrafast"
	}
	saved := false
	if explicitGlobal {
		saved = env.saveConfigValue("agent.service_tier", t.Saved)
	}
	scope := scopeOutcome(explicitGlobal, saved)
	return textResult("  ✓ " + feature + " set to " + strings.ToUpper(t.Saved) + " " + scope)
}

func splitScopeFlags(raw string) (arg string, explicitGlobal bool) {
	var keep []string
	for _, tok := range strings.Fields(strings.ToLower(strings.TrimSpace(raw))) {
		switch tok {
		case "--global":
			explicitGlobal = true
		case "--session":
			// explicit no-op
		default:
			keep = append(keep, tok)
		}
	}
	return strings.Join(keep, " "), explicitGlobal
}

func scopeOutcome(explicitGlobal, saved bool) string {
	if saved {
		return "(saved to config)"
	}
	if explicitGlobal {
		return "(session only; config save failed)"
	}
	return "(this session — use --global to persist)"
}

func serviceTierWord(tier string) string {
	switch tier {
	case "priority":
		return "fast"
	case "":
		return "normal"
	}
	return tier
}

func (e *Env) fastAvailable() bool {
	m := e.Model
	p := e.Provider
	base := e.BaseURL
	if modelSupportsFastMode(m, p, base) {
		return true
	}
	return false
}

func (e *Env) fastFeatureName() string {
	// Official: anthropic probe False → OpenAI branding (even for Grok).
	if isAnthropicFastModel(e.Model) {
		return "Anthropic Fast Mode"
	}
	return "Priority Processing"
}

func (e *Env) ultrafastOffered() bool {
	// Without Codex credentials / Bedrock routes, ultrafast is not offered.
	return false
}

func stripVendorPrefix(model string) string {
	raw := strings.ToLower(strings.TrimSpace(model))
	if i := strings.Index(raw, "/"); i >= 0 {
		return raw[i+1:]
	}
	return raw
}

func isAnthropicFastModel(model string) bool {
	name := strings.ToLower(strings.TrimSpace(model))
	if i := strings.Index(name, ":"); i >= 0 {
		name = name[:i]
	}
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	name = dottedToDashDigits(name)
	name = trimDatedSuffix(name)
	switch name {
	case "claude-opus-4-8", "claude-opus-5", "claude-opus-5-5", "claude-fable-5-2", "claude-mythos-5-2":
		return true
	}
	return false
}

func dottedToDashDigits(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '.' && i > 0 && i+1 < len(s) && s[i-1] >= '0' && s[i-1] <= '9' && s[i+1] >= '0' && s[i+1] <= '9' {
			b.WriteByte('-')
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func trimDatedSuffix(s string) string {
	// strip -\d{8}$
	if len(s) > 9 && s[len(s)-9] == '-' {
		ok := true
		for _, c := range s[len(s)-8:] {
			if c < '0' || c > '9' {
				ok = false
				break
			}
		}
		if ok {
			return s[:len(s)-9]
		}
	}
	return s
}

func isOpenAIFastModel(model string) bool {
	base := stripVendorPrefix(model)
	if i := strings.Index(base, ":"); i >= 0 {
		base = base[:i]
	}
	if base == "" || strings.Contains(base, "codex") {
		return false
	}
	for _, p := range []string{"gpt-", "o1", "o3", "o4"} {
		if strings.HasPrefix(base, p) {
			return true
		}
	}
	return false
}

func isGrok46(model string) bool {
	name := strings.ToLower(strings.TrimSpace(model))
	name = strings.ReplaceAll(name, "_", "-")
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	return name == "grok-4.6" || strings.HasPrefix(name, "grok-4.6-")
}

func modelSupportsFastMode(model, provider, baseURL string) bool {
	_ = provider
	_ = baseURL
	// Bedrock ultrafast routes omitted until those models appear in fixtures.
	return isAnthropicFastModel(model) || isOpenAIFastModel(model) || isGrok46(model)
}
