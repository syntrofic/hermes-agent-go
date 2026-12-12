package slash

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/personality"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func cmdPersonality(_, raw string, env *Env) Result {
	arg := commandArg(raw, false)
	cfg := env.loadUserConfigMerged()
	if arg == "" {
		current := personality.ActiveName(cfg)
		var b strings.Builder
		b.WriteString("\n+--------------------------------------------------+\n")
		b.WriteString("|" + center("(^o^)/ Personalities", 50) + "|\n")
		b.WriteString("+--------------------------------------------------+\n\n")
		mark := " *"
		if current != "" {
			mark = "  "
		}
		fmt.Fprintf(&b, " %s%-12s - %s\n", mark, "none", "(no personality overlay)")
		for _, e := range personality.Available(cfg) {
			mark = "  "
			if e.Name == current {
				mark = " *"
			}
			fmt.Fprintf(&b, " %s%-12s - %s\n", mark, e.Name, e.Description)
		}
		b.WriteString("\n  Usage: /personality <name>   (* = active)\n\n")
		return Result{Output: b.String()}
	}
	name, prompt, err := personality.Resolve(arg, cfg)
	if err != nil {
		avail := personality.Available(cfg)
		names := make([]string, 0, len(avail))
		for _, e := range avail {
			names = append(names, e.Name)
		}
		return lines(
			"(._.) Unknown personality: "+strings.ToLower(strings.TrimSpace(arg)),
			"  Available: none, "+strings.Join(names, ", "),
		)
	}
	saved := personality.Persist(env.hermesHome(), name)
	scope := "(session only)"
	face := "(^_^)"
	if saved {
		scope = "(saved to config)"
		face = "(^_^)b"
	}
	env.Personality = name
	env.EphemeralPrompt = prompt
	if name == "" {
		if a := agentSystemPrompt(cfg); a != "" {
			env.EphemeralPrompt = a
		} else {
			env.EphemeralPrompt = ""
		}
		return lines(face+" Personality cleared "+scope, "  No personality overlay — using base agent behavior.")
	}
	return lines(face+" Personality set to '"+name+"' "+scope, `  "`+ellipsize(prompt, 60)+`"`)
}

func agentSystemPrompt(cfg *pyval.Map) string {
	if cfg == nil {
		return ""
	}
	if a, ok := cfg.M["agent"].(*pyval.Map); ok {
		return personality.PromptText(a.M["system_prompt"])
	}
	return ""
}

func ellipsize(text string, limit int) string {
	r := []rune(text)
	if len(r) <= limit {
		return text
	}
	return string(r[:limit]) + "..."
}

// loadUserConfigMerged is load_config()-lite for slash: user file + defaults + expand + managed.
func (e *Env) loadUserConfigMerged() *pyval.Map {
	path := filepath.Join(e.hermesHome(), "config.yaml")
	cfg, err := config.Load(path)
	if err != nil || cfg == nil {
		return pyval.NewMap()
	}
	return cfg
}
