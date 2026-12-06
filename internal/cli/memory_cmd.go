package cli

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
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
