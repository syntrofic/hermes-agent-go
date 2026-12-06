package cli

import (
	"fmt"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Official hermes_cli/moa_cmd.py (v0.23.6). `moa configure` (interactive model picker over the
// provider inventory) is not ported yet.
func init() {
	Register("moa", cmdMoa)
	Register("moa list", cmdMoa)
	Register("moa delete", cmdMoa)
}

func cmdMoa(c *Ctx) int {
	cfg, err := config.LoadForSave(home.ConfigPath())
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	sub := strArg(c, "moa_command")
	switch sub {
	case "", "list", "ls":
		printMoaConfig(c, cfg)
		return 0
	case "delete":
		return moaDelete(c, cfg)
	}
	fmt.Fprintf(c.Stderr, "Unknown moa subcommand: %s\n", sub)
	return 1
}

func moaSection(cfg *pyval.Map) *pyval.Map { return config.NormalizeMoaConfig(cfg.M["moa"]) }

func formatMoaSlot(slot *pyval.Map) string {
	label := fmt.Sprintf("%s:%s", pyval.Str(slot.M["provider"]), pyval.Str(slot.M["model"]))
	if e := strings.TrimSpace(pyStrOrCLI(slot.M["reasoning_effort"])); e != "" {
		return label + " [reasoning=" + e + "]"
	}
	return label
}

func pyStrOrCLI(v any) string {
	if s := pyTruthyStr(v); s != "" {
		if str, ok := v.(string); ok {
			return str
		}
		return pyval.Str(v)
	}
	return ""
}

func moaProviderMismatch(cfg *pyval.Map, agg *pyval.Map) string {
	main := ""
	if m, ok := cfg.M["model"].(*pyval.Map); ok {
		main = strings.ToLower(strings.TrimSpace(pyStrOrCLI(m.M["provider"])))
	}
	aggp := strings.ToLower(strings.TrimSpace(pyStrOrCLI(agg.M["provider"])))
	if main == "" || aggp == "" || main == "moa" || main == "auto" || main == aggp {
		return ""
	}
	return fmt.Sprintf("Aggregator is on %s; the whole tool loop will be billed there, not to %s.", aggp, main)
}

func printMoaConfig(c *Ctx, cfg *pyval.Map) {
	m := moaSection(cfg)
	w := c.Stdout
	fmt.Fprintln(w, "Mixture of Agents presets")
	fmt.Fprintf(w, "Default: %s\n", m.M["default_preset"])
	active := m.M["active_preset"].(string)
	if active == "" {
		active = "(off)"
	}
	fmt.Fprintf(w, "Active in config: %s\n", active)
	presets := m.M["presets"].(*pyval.Map)
	for _, name := range presets.Keys {
		p := presets.M[name].(*pyval.Map)
		mark := " "
		if name == m.M["default_preset"] {
			mark = "*"
		}
		fmt.Fprintf(w, "\n%s %s\n", mark, name)
		fmt.Fprintln(w, "  Reference models (advise once per user turn by default):")
		for i, s := range p.M["reference_models"].([]any) {
			fmt.Fprintf(w, "    %d. %s\n", i+1, formatMoaSlot(s.(*pyval.Map)))
		}
		agg := p.M["aggregator"].(*pyval.Map)
		fmt.Fprintf(w, "  Aggregator: %s (acting model — runs every step and carries almost all of the cost)\n", formatMoaSlot(agg))
		if n := moaProviderMismatch(cfg, agg); n != "" {
			fmt.Fprintf(w, "    note: %s\n", n)
		}
	}
}

func moaDelete(c *Ctx, cfg *pyval.Map) int {
	m := moaSection(cfg)
	name := strings.TrimSpace(strArg(c, "name"))
	if name == "" {
		fmt.Fprintln(c.Stderr, "Usage: hermes moa delete <name>")
		return 1
	}
	presets := m.M["presets"].(*pyval.Map)
	if _, ok := presets.M[name]; !ok {
		fmt.Fprintf(c.Stderr, "Unknown MoA preset: %s\n", name)
		return 1
	}
	if len(presets.Keys) <= 1 {
		fmt.Fprintln(c.Stderr, "Cannot delete the only MoA preset")
		return 1
	}
	presets.Delete(name)
	if m.M["default_preset"] == name {
		m.Set("default_preset", presets.Keys[0])
	}
	if m.M["active_preset"] == name {
		m.Set("active_preset", "")
	}
	cfg.Set("moa", config.NormalizeMoaConfig(m))
	if err := config.SaveConfig(home.ConfigPath(), cfg); err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	fmt.Fprintf(c.Stdout, "Deleted MoA preset: %s\n", name)
	return 0
}
