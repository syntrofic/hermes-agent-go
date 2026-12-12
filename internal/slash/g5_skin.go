package slash

import (
	"fmt"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/skins"
)

func cmdSkin(_, raw string, env *Env) Result {
	name := strings.ToLower(commandArg(raw, false))
	list := skins.List()
	if name == "" {
		current := env.ActiveSkin
		if current == "" {
			current = "default"
		}
		var b strings.Builder
		fmt.Fprintf(&b, "\n  Current skin: %s\n  Available skins:\n", current)
		for _, s := range list {
			marker := "  "
			if s.Name == current {
				marker = " ●"
			}
			source := ""
			if s.Source == "user" {
				source = " (user)"
			}
			fmt.Fprintf(&b, "   %s %s%s — %s\n", marker, s.Name, source, s.Description)
		}
		fmt.Fprintf(&b, "\n  Usage: /skin <name>\n  Custom skins: drop a YAML file in %s/skins/\n\n", displayHome(env))
		return Result{Output: b.String()}
	}
	avail := map[string]bool{}
	names := make([]string, 0, len(list))
	for _, s := range list {
		avail[s.Name] = true
		names = append(names, s.Name)
	}
	if !avail[name] {
		sort.Strings(names)
		return lines("  Unknown skin: "+name, "  Available: "+strings.Join(names, ", "))
	}
	env.ActiveSkin = name
	if env.OnSkinChange != nil {
		env.OnSkinChange(name)
	}
	saved := ""
	if env.saveConfigValue("display.skin", name) {
		saved = " (saved)"
	}
	out := lines("  Skin set to: "+name+saved, "  Note: banner colors will update on next session start.")
	// _apply_tui_skin_style is false without a prompt_toolkit app (scriptable path).
	return out
}

func displayHome(env *Env) string {
	if env.HomeDisplay != "" {
		// HomeDisplay is already a display path like ~/.hermes
		return strings.TrimRight(env.HomeDisplay, "/")
	}
	return home.Display()
}
