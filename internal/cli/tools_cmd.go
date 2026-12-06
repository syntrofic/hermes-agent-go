package cli

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/toolsets"
)

// Official hermes_cli/tools_config_mcp.py tools_disable_enable_command (v0.23.6).
func init() {
	Register("tools list", cmdToolsListEnableDisable)
	Register("tools enable", cmdToolsListEnableDisable)
	Register("tools disable", cmdToolsListEnableDisable)
}

func cliPrintInfo(w io.Writer, s string) { fmt.Fprintln(w, config.Color("  "+s, config.ColorDim)) }
func cliPrintSuccess(w io.Writer, s string) {
	fmt.Fprintln(w, config.Color("✓ "+s, config.ColorGreen))
}
func cliPrintWarning(w io.Writer, s string) {
	fmt.Fprintln(w, config.Color("⚠ "+s, config.ColorYellow))
}
func cliPrintError(w io.Writer, s string) { fmt.Fprintln(w, config.Color("✗ "+s, config.ColorRed)) }

func cmdToolsListEnableDisable(c *Ctx) int {
	action := strArg(c, "tools_action")
	platform := strArg(c, "platform")
	if platform == "" {
		platform = "cli"
	}
	cfg, err := config.LoadForSave(home.ConfigPath())
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	v := toolsets.NewView(cfg)
	valid := toolsets.Set{}
	for _, p := range toolsets.Data.PlatformOrder {
		valid[p] = true
	}
	if !valid[platform] {
		valid = v.KnownPlatforms()
	}
	if !valid[platform] {
		cliPrintError(c.Stdout, fmt.Sprintf("Unknown platform '%s'. Valid: %s", platform, strings.Join(valid.Sorted(), ", ")))
		return 0
	}
	if action == "list" {
		enabled := v.PlatformTools(cfg, platform, false)
		ms, _ := cfg.M["mcp_servers"].(*pyval.Map)
		printToolsList(c.Stdout, v, enabled, ms, platform, v.PartiallyStripped(cfg, enabled))
		return 0
	}
	targets := listArgStrings(c, "names")
	var tsTargets, mcpTargets []string
	for _, t := range targets {
		if strings.Contains(t, ":") {
			mcpTargets = append(mcpTargets, t)
		} else {
			tsTargets = append(tsTargets, t)
		}
	}
	validTS := toolsets.ConfigurableKeys()
	for k := range v.PluginKeys() {
		validTS[k] = true
	}
	rejected := map[string]bool{}
	for _, n := range tsTargets {
		if !validTS[n] {
			cliPrintError(c.Stdout, fmt.Sprintf("Unknown toolset '%s'", n))
			rejected[n] = true
		}
	}
	for _, n := range tsTargets {
		if validTS[n] && !toolsets.AllowedForPlatform(n, platform) {
			allowed := append([]string{}, toolsets.Data.Restrictions[n]...)
			sort.Strings(allowed)
			cliPrintError(c.Stdout, fmt.Sprintf("Toolset '%s' is not available on platform '%s' (only: %s)", n, platform, strings.Join(allowed, ", ")))
			rejected[n] = true
		}
	}
	var keep []string
	for _, n := range tsTargets {
		if !rejected[n] {
			keep = append(keep, n)
		}
	}
	if len(keep) > 0 {
		enabled := v.PlatformTools(cfg, platform, false)
		upd := toolsets.Set{}
		for k := range enabled {
			upd[k] = true
		}
		for _, n := range keep {
			if action == "disable" {
				delete(upd, n)
			} else {
				upd[n] = true
			}
		}
		v.SavePlatformTools(cfg, platform, upd)
		if err := config.SaveConfig(home.ConfigPath(), cfg); err != nil {
			fmt.Fprintf(c.Stderr, "Error: %v\n", err)
			return 1
		}
	}
	failed := map[string]bool{}
	if len(mcpTargets) > 0 {
		failed = applyMCPToolChange(cfg, mcpTargets, action)
		var srvs []string
		for s := range failed {
			srvs = append(srvs, s)
		}
		// official iterates a Python set; with one failed server the order is moot.
		sort.Strings(srvs)
		for _, s := range srvs {
			cliPrintError(c.Stdout, fmt.Sprintf("MCP server '%s' not found in config", s))
		}
	}
	if err := config.SaveConfig(home.ConfigPath(), cfg); err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	var ok []string
	for _, t := range targets {
		if rejected[t] {
			continue
		}
		if strings.Contains(t, ":") && failed[strings.SplitN(t, ":", 2)[0]] {
			continue
		}
		ok = append(ok, t)
	}
	if len(ok) > 0 {
		verb := "Enabled"
		if action == "disable" {
			verb = "Disabled"
		}
		cliPrintSuccess(c.Stdout, verb+": "+strings.Join(ok, ", "))
	}
	return 0
}

func applyMCPToolChange(cfg *pyval.Map, targets []string, action string) map[string]bool {
	failed := map[string]bool{}
	ms, _ := cfg.M["mcp_servers"].(*pyval.Map)
	for _, t := range targets {
		parts := strings.SplitN(t, ":", 2)
		srv, tool := parts[0], parts[1]
		var sc *pyval.Map
		if ms != nil {
			sc, _ = ms.M[srv].(*pyval.Map)
		}
		if sc == nil {
			failed[srv] = true
			continue
		}
		tc, ok := sc.M["tools"].(*pyval.Map)
		if !ok {
			if _, present := sc.M["tools"]; !present {
				tc = pyval.NewMap()
				sc.Set("tools", tc)
			} else {
				tc = pyval.NewMap()
				sc.Set("tools", tc)
			}
		}
		var exclude []any
		if l, ok := tc.M["exclude"].([]any); ok {
			exclude = append(exclude, l...)
		}
		if action != "disable" {
			var kept []any
			for _, e := range exclude {
				if e != tool {
					kept = append(kept, e)
				}
			}
			exclude = kept
		} else {
			found := false
			for _, e := range exclude {
				if e == tool {
					found = true
				}
			}
			if !found {
				exclude = append(exclude, tool)
			}
		}
		if exclude == nil {
			exclude = []any{}
		}
		tc.Set("exclude", exclude)
	}
	return failed
}

func printToolsList(w io.Writer, v *toolsets.View, enabled toolsets.Set, ms *pyval.Map, platform string, stripped map[string]toolsets.Stripped) {
	builtin := toolsets.ConfigurableKeys()
	var eff [][3]string
	for _, e := range v.EffectiveConfigurable() {
		if toolsets.AllowedForPlatform(e[0], platform) {
			eff = append(eff, e)
		}
	}
	rows := func(entries [][3]string) {
		for _, e := range entries {
			status := config.Color("✗ disabled", config.ColorRed)
			if enabled[e[0]] {
				status = config.Color("✓ enabled", config.ColorGreen)
			}
			fmt.Fprintf(w, "  %s  %s  %s\n", status, e[0], config.Color(e[1], config.ColorDim))
			if s, ok := stripped[e[0]]; ok && enabled[e[0]] {
				fmt.Fprintln(w, config.Color(fmt.Sprintf("      ⚠ %s removed by agent.disabled_toolsets: %s (%s)",
					strings.Join(s.Tools, ", "), strings.Join(s.By, ", "), s.Hint), config.ColorYellow))
			}
		}
	}
	fmt.Fprintf(w, "Built-in toolsets (%s):\n", platform)
	var b, p [][3]string
	for _, e := range eff {
		if builtin[e[0]] {
			b = append(b, e)
		} else {
			p = append(p, e)
		}
	}
	rows(b)
	if len(p) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintf(w, "Plugin toolsets (%s):\n", platform)
		rows(p)
	}
	if ms != nil && len(ms.Keys) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "MCP servers:")
		for _, name := range ms.Keys {
			sc, _ := ms.M[name].(*pyval.Map)
			var tc *pyval.Map
			if sc != nil {
				tc, _ = sc.M["tools"].(*pyval.Map)
			}
			var exclude []any
			var include any
			hasInclude := false
			if tc != nil {
				exclude, _ = tc.M["exclude"].([]any)
				include, hasInclude = tc.M["include"]
			}
			if il, ok := include.([]any); ok && hasInclude {
				s := joinStrs(il)
				if s == "" {
					s = "(none)"
				}
				cliPrintInfo(w, fmt.Sprintf("%s  [include only: %s]", name, s))
			} else if len(exclude) > 0 {
				cliPrintInfo(w, fmt.Sprintf("%s  [excluded: %s]", name, config.Color(joinStrs(exclude), config.ColorYellow)))
			} else {
				cliPrintInfo(w, fmt.Sprintf("%s  %s", name, config.Color("all tools enabled", config.ColorDim)))
			}
		}
	}
}

func joinStrs(l []any) string {
	ss := make([]string, len(l))
	for i, x := range l {
		ss[i] = pyval.Str(x)
	}
	return strings.Join(ss, ", ")
}
