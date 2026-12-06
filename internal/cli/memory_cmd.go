package cli

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/plugins"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/toolsets"
)

// Official hermes_cli/main_agent_cmds.py _cmd_memory_off / _cmd_memory_reset.
func init() {
	Register("memory off", cmdMemoryOff)
	Register("memory reset", cmdMemoryReset)
}

func cmdMemoryOff(c *Ctx) int {
	if err := home.EnsureSkeleton(); err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	path := home.ConfigPath()
	user, _ := config.LoadUser(path)
	edit := config.KV{Key: "memory.provider", Value: ""}
	if user != nil {
		if v, has := user.M["memory"]; has && !isPyMap(v) {
			m := pyval.NewMap()
			m.Set("provider", "")
			edit = config.KV{Key: "memory", Value: m}
		}
	}
	if err := config.UpdateUserConfig(path, edit); err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	fmt.Fprint(c.Stdout, "\n  ✓ Memory provider: built-in only\n  Saved to config.yaml\n\n")
	return 0
}

// pyThousands is Python's f"{n:,}".
func pyThousands(n int64) string {
	s := fmt.Sprint(n)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var out []byte
	for i := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, s[i])
	}
	if neg {
		return "-" + string(out)
	}
	return string(out)
}

func cmdMemoryReset(c *Ctx) int {
	if err := home.EnsureSkeleton(); err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	memDir := filepath.Join(home.Dir(), "memories")
	target := strArg(c, "target")
	if target == "" {
		target = "all"
	}
	type entry struct{ name, desc string }
	var want []entry
	if target == "all" || target == "memory" {
		want = append(want, entry{"MEMORY.md", "agent notes"})
	}
	if target == "all" || target == "user" {
		want = append(want, entry{"USER.md", "user profile"})
	}
	var existing []entry
	for _, e := range want {
		if _, err := os.Stat(filepath.Join(memDir, e.name)); err == nil {
			existing = append(existing, e)
		}
	}
	if len(existing) == 0 {
		fmt.Fprintf(c.Stdout, "\n  Nothing to reset — no memory files found in %s/memories/\n\n", home.Display())
		return 0
	}
	fmt.Fprintln(c.Stdout, "\n  This will permanently erase the following memory files:")
	for _, e := range existing {
		var size int64
		if st, err := os.Stat(filepath.Join(memDir, e.name)); err == nil {
			size = st.Size()
		}
		fmt.Fprintf(c.Stdout, "    ◆ %s (%s) — %s bytes\n", e.name, e.desc, pyThousands(size))
	}
	if !boolArg(c, "yes") {
		fmt.Fprint(c.Stdout, "\n  Type 'yes' to confirm: ")
		line, err := bufio.NewReader(c.Stdin).ReadString('\n')
		if err != nil && line == "" {
			fmt.Fprint(c.Stdout, "\n  Cancelled.\n\n")
			return 0
		}
		if strings.ToLower(strings.TrimSpace(line)) != "yes" {
			fmt.Fprint(c.Stdout, "  Cancelled.\n\n")
			return 0
		}
	}
	for _, e := range existing {
		if err := os.Remove(filepath.Join(memDir, e.name)); err != nil {
			fmt.Fprintf(c.Stderr, "Error: %v\n", err)
			return 1
		}
		fmt.Fprintf(c.Stdout, "  ✓ Deleted %s (%s)\n", e.name, e.desc)
	}
	fmt.Fprintf(c.Stdout, "\n  Memory reset complete. New sessions will start with a blank slate.\n  Files were in: %s/memories/\n\n", home.Display())
	return 0
}

func isPyMap(v any) bool { _, ok := v.(*pyval.Map); return ok }

func init() { Register("memory status", cmdMemoryStatus) }

func memMark(enabled bool) string {
	if enabled {
		return "enabled ✓"
	}
	return "disabled ✗"
}

// cmdMemoryStatus is hermes_cli/memory_setup.py cmd_status. Memory providers are Python plugins;
// Go reports a configured provider that has no plugin directory as not installed (official copy),
// and lists no installed provider plugins (loading provider code is G2 plugin execution).
func cmdMemoryStatus(c *Ctx) int {
	cfg, err := config.LoadForSave(home.ConfigPath())
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	mem, _ := cfg.M["memory"].(*pyval.Map)
	if mem == nil {
		mem = pyval.NewMap()
	}
	get := func(k string, def any) any {
		if v, ok := mem.M[k]; ok {
			return v
		}
		return def
	}
	providerName := ""
	if pv := get("provider", ""); pyTruthyStr(pv) != "" {
		providerName = pyval.Str(pv)
	}
	v := toolsets.NewView(cfg)
	cliTools := v.PlatformTools(cfg, "cli", false)
	flags := [2]bool{}
	for i, k := range []string{"memory_enabled", "user_profile_enabled"} {
		flags[i] = plugins.IsTruthyValue(mem.M[k], true)
	}
	toolOn := cliTools["memory"] && (flags[0] || flags[1])
	w := c.Stdout
	fmt.Fprintln(w, "\nMemory status\n"+strings.Repeat("─", 40))
	fmt.Fprintln(w, "  Built-in (MEMORY.md / USER.md):")
	fmt.Fprintf(w, "    Memory injection:   %s\n", memMark(pyTruthy(get("memory_enabled", true))))
	fmt.Fprintf(w, "    User profile:       %s\n", memMark(pyTruthy(get("user_profile_enabled", true))))
	fmt.Fprintf(w, "    Memory tool:        %s\n", memMark(toolOn))
	if providerName != "" {
		fmt.Fprintf(w, "  Provider:  %s\n", providerName)
	} else {
		fmt.Fprintln(w, "  Provider:  (none — built-in only)")
	}
	if providerName != "" {
		pc, _ := mem.M[providerName].(*pyval.Map)
		if pc != nil && len(pc.Keys) > 0 {
			fmt.Fprintf(w, "\n  %s config:\n", providerName)
			for _, k := range pc.Keys {
				fmt.Fprintf(w, "    %s: %s\n", k, pyval.Str(pc.M[k]))
			}
		}
		fmt.Fprintln(w, "\n  Plugin:    NOT installed ✗")
		if memoryPlugins[providerName] && !memoryProviderDirExists(providerName) {
			fmt.Fprintf(w, "  Install it with: %s\n", installCommand(providerName))
		} else {
			fmt.Fprintf(w, "  Install the '%s' memory plugin to ~/.hermes/plugins/\n", providerName)
		}
	}
	fmt.Fprintln(w)
	return 0
}

func memoryProviderDirExists(name string) bool {
	st, err := os.Stat(filepath.Join(home.Dir(), "plugins", name))
	return err == nil && st.IsDir()
}

func pyTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case int64:
		return x != 0
	case float64:
		return x != 0
	case []any:
		return len(x) > 0
	case *pyval.Map:
		return len(x.Keys) > 0
	}
	return true
}
