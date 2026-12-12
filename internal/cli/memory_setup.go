package cli

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/plugins"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"golang.org/x/term"
)

type memoryWizard struct {
	*Ctx
	in *bufio.Reader
}

func memoryText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

func (w *memoryWizard) choose(title string, items []string, current int) int {
	if stdinIsTTY(w.Stdin) && stdoutIsTTY(w.Stdout) && os.Getenv("TERM") != "dumb" {
		fd := int(w.Stdin.(*os.File).Fd())
		if state, e := term.MakeRaw(fd); e == nil {
			defer term.Restore(fd, state)
			fmt.Fprint(w.Stdout, "\x1b[?1049h\x1b[?25l")
			defer fmt.Fprint(w.Stdout, "\x1b[0m\x1b[?25h\x1b[?1049l")
			for {
				_, h, e := term.GetSize(fd)
				if e != nil || h < 5 {
					return -1
				}
				fmt.Fprintf(w.Stdout, "\x1b[H\x1b[2J  %s\r\n  ↑/↓ move   ENTER confirm   ESC/q cancel\r\n\r\n", memoryText(title))
				top := max(0, current-(h-5))
				for i := top; i < min(len(items), top+h-4); i++ {
					mark := "○"
					if current == i {
						mark = "●"
					}
					fmt.Fprintf(w.Stdout, "  (%s) %s\r\n", mark, memoryText(items[i]))
				}
				k, e := browseReadKey(w.in, fd)
				if e != nil {
					return -1
				}
				switch k {
				case 27, 3, 4, 'q':
					return -1
				case 13, 10, ' ':
					return current
				case browseUp, 'k':
					current = (current + len(items) - 1) % len(items)
				case browseDown, 'j':
					current = (current + 1) % len(items)
				}
			}
		}
	}
	fmt.Fprintln(w.Stdout, config.Color("\n  "+memoryText(title), config.ColorYellow))
	fmt.Fprintln(w.Stdout, config.Color("  Select by number, Enter to confirm.\n", config.ColorDim))
	for i, label := range items {
		marker := "(○)"
		if current == i {
			marker = config.Color("(●)", config.ColorGreen)
		}
		fmt.Fprintf(w.Stdout, "  %s %2d. %s\n", marker, i+1, memoryText(label))
	}
	fmt.Fprintln(w.Stdout)
	fmt.Fprint(w.Stdout, config.Color(fmt.Sprintf("  Choice [default %d]: ", current+1), config.ColorDim))
	line, e := w.in.ReadString('\n')
	if e != nil && line == "" {
		return -1
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return current
	}
	n, e := strconv.Atoi(line)
	if e != nil {
		return -1
	}
	if n < 1 || n > len(items) {
		return current
	}
	return n - 1
}

func (w *memoryWizard) prompt(label, def string, secret bool) (string, bool) {
	if def != "" {
		label += " [" + def + "]"
	}
	fmt.Fprintf(w.Stdout, "  %s: ", memoryText(label))
	if secret && stdinIsTTY(w.Stdin) {
		b, e := term.ReadPassword(int(w.Stdin.(*os.File).Fd()))
		fmt.Fprintln(w.Stdout)
		return strings.TrimSpace(string(b)), e == nil
	}
	line, e := w.in.ReadString('\n')
	if e != nil && line == "" {
		return "", false
	}
	line = strings.TrimSpace(line)
	if line == "" {
		line = def
	}
	return line, true
}

func (w *memoryWizard) fields(p plugins.MemoryCandidate, values, env *pyval.Map) bool {
	fmt.Fprintf(w.Stdout, "\n  Configuring %s:\n\n", p.Name)
next:
	for _, field := range p.Fields {
		key := field["key"].(string)
		desc, ok := field["description"].(string)
		if !ok {
			desc = key
		}
		def := field["default"]
		if d, ok := field["default_from"].(map[string]any); ok {
			ref, _ := d["field"].(string)
			opts, _ := d["map"].(map[string]any)
			if v, ok := opts[pyval.Str(values.M[ref])]; ok && pyTruthy(values.M[ref]) {
				def = v
			}
		}
		when, _ := field["when"].(map[string]any)
		for k, v := range when {
			if !reflect.DeepEqual(values.M[k], v) {
				continue next
			}
		}
		envKey, _ := field["env_var"].(string)
		if envKey != "" {
			if e := config.ValidateEnvName(envKey); e != nil {
				fmt.Fprintf(w.Stdout, "  Skipping %s: %s\n", memoryText(envKey), memoryText(e.Error()))
				continue
			}
		}
		secret := field["secret"] == true
		if opts, ok := field["choices"].([]any); ok && len(opts) > 0 && !secret {
			current, exists := values.Get(key)
			if !exists {
				current = def
			}
			labels := make([]string, len(opts))
			for i, v := range opts {
				labels[i] = pyval.Str(v)
			}
			idx := w.choose("  "+desc, labels, max(0, slices.Index(labels, pyval.Str(current))))
			if idx < 0 {
				return false
			}
			values.Set(key, opts[idx])
			continue
		}
		fallback := ""
		if secret {
			var existing string
			if envKey != "" {
				existing, _ = config.GetEnvValue(envKey)
			}
			if existing != "" {
				mask := "set"
				if r := []rune(existing); len(r) > 4 {
					mask = "..." + string(r[len(r)-4:])
				}
				desc += " (current: " + mask + ", blank to keep)"
			} else if url, _ := field["url"].(string); url != "" {
				fmt.Fprintln(w.Stdout, "  Get yours at "+memoryText(url))
			}
		} else {
			if v := values.M[key]; pyTruthy(v) {
				def = v
			}
			if pyTruthy(def) {
				fallback = pyval.Str(def)
			}
		}
		val, ok := w.prompt(desc, fallback, secret)
		if !ok {
			return false
		}
		if val != "" {
			if !secret {
				values.Set(key, val)
			}
			if _, has := env.Get(envKey); envKey != "" && (secret || !has) {
				env.Set(envKey, val)
			}
		}
	}
	return true
}

func (w *memoryWizard) cancelled() int {
	fmt.Fprint(w.Stdout, "\n  Cancelled. No changes saved.\n\n")
	return 0
}
func (w *memoryWizard) fail(err error) int {
	fmt.Fprintf(w.Stderr, "Memory setup failed: %v\n", err)
	return 1
}

func cmdMemorySetup(c *Ctx) int {
	w := &memoryWizard{Ctx: c, in: bufio.NewReader(c.Stdin)}
	name := strArg(c, "provider")
	all := plugins.MemoryCandidates(home.Dir())
	items := []string{}
	providers := []plugins.MemoryCandidate{}
	idx, found := -1, false
	for _, p := range all {
		if p.Name == name {
			found = true
		}
		if p.Disabled {
			continue
		}
		if p.Name == name {
			idx = len(items)
		}
		providers = append(providers, p)
		items = append(items, p.Name+" - — "+p.SetupHint())
	}
	if name != "" && idx < 0 {
		fmt.Fprintf(c.Stdout, "\n  Memory provider '%s' not found.\n", memoryText(name))
		if !found && memoryPlugins[name] && !memoryProviderDirExists(name) {
			fmt.Fprintf(c.Stdout, "  It is a catalog plugin that is not installed. Install it with: %s\n\n", installCommand(name))
		} else {
			fmt.Fprint(c.Stdout, "  Run 'hermes memory setup' to see available providers.\n\n")
		}
		return 0
	}
	if name == "" {
		if len(items) == 0 {
			fmt.Fprint(c.Stdout, "\n  No memory provider plugins detected.\n  Install one from the plugin catalog (e.g. `hermes plugins install honcho`; `hermes plugins browse` lists them) and try again.\n\n")
			return 0
		}
		current := plugins.ActiveMemoryProvider(home.Dir())
		idx = len(items)
		for i, p := range providers {
			if p.Name == current {
				idx = i
			}
		}
		items = append(items, "Built-in only - — MEMORY.md / USER.md (default)")
		idx = w.choose("Memory provider setup", items, idx)
		if idx < 0 {
			return w.cancelled()
		}
		if idx >= len(providers) {
			return cmdMemoryOff(c)
		}
	}
	p := providers[idx]
	if p.PostSetup || p.DynamicSchema {
		return w.fail(fmt.Errorf("the %s plugin requires a Python setup hook or dynamic configuration schema", p.Name))
	}
	// Treat sidecar checks as metadata. A plugin-supplied command line must
	// never run as a side effect of choosing a provider.
	deps, _ := p.Manifest["external_dependencies"].([]any)
	for _, raw := range deps {
		d, _ := raw.(map[string]any)
		check, _ := d["check"].(string)
		install, _ := d["install"].(string)
		args := strings.Fields(check)
		if len(args) == 0 || install == "" {
			continue
		}
		if _, e := exec.LookPath(args[0]); e != nil {
			fmt.Fprintf(w.Stdout, "\n  ⚠ '%s' not found. Install with:\n    %s\n", memoryText(pyval.Str(d["name"])), memoryText(install))
		}
	}
	env, values := pyval.NewMap(), pyval.NewMap()
	if name == "" {
		cfg, e := config.LoadForSave(home.ConfigPath())
		if e != nil {
			return w.fail(e)
		}
		if mem, ok := cfg.M["memory"].(*pyval.Map); ok {
			if pc, ok := mem.M[p.Name].(*pyval.Map); ok {
				values = pc
			}
		}
		if len(p.Fields) > 0 && !w.fields(p, values, env) {
			return w.cancelled()
		}
	}
	// Do not persist the pre-prompt config snapshot. An unrelated update made
	// while waiting for the user must survive the activation.
	for _, k := range env.Keys {
		if e := config.SaveEnvValue(k, env.M[k].(string)); e != nil {
			return w.fail(e)
		}
	}
	if e := config.UpdateUserConfig(home.ConfigPath(), config.KV{Key: "memory.provider", Value: p.Name}); e != nil {
		return w.fail(e)
	}
	fmt.Fprintf(w.Stdout, "\n  Memory provider: %s\n  Activation saved to config.yaml\n", p.Name)
	if name == "" {
		if len(values.Keys) > 0 {
			fmt.Fprintln(w.Stdout, "  Provider config saved")
		}
		if len(env.Keys) > 0 {
			fmt.Fprintln(w.Stdout, "  API keys saved to .env")
		}
		fmt.Fprintln(w.Stdout, "\n  Start a new session to activate.")
	}
	fmt.Fprintln(w.Stdout)
	return 0
}

// renderMemoryPlugins is the status portion independent of built-in memory.
func renderMemoryPlugins(c *Ctx, name string, mem *pyval.Map) {
	all := plugins.MemoryCandidates(home.Dir())
	var p *plugins.MemoryCandidate
	for i := range all {
		if all[i].Name == name {
			p = &all[i]
			break
		}
	}
	w := c.Stdout
	if name != "" {
		if pc, ok := mem.M[name].(*pyval.Map); ok && len(pc.Keys) > 0 {
			safe := config.RedactValue(pc, 0).(*pyval.Map)
			if p != nil {
				for _, field := range p.Fields {
					if key, _ := field["key"].(string); field["secret"] == true && pyTruthy(safe.M[key]) {
						safe.Set(key, "***")
					}
				}
			}
			fmt.Fprintf(w, "\n  %s config:\n", name)
			for _, k := range safe.Keys {
				fmt.Fprintf(w, "    %s: %s\n", k, pyval.Str(safe.M[k]))
			}
		}
		switch {
		case p == nil:
			fmt.Fprintln(w, "\n  Plugin:    NOT installed ✗")
			if memoryPlugins[name] && !memoryProviderDirExists(name) {
				fmt.Fprintf(w, "  Install it with: %s\n", installCommand(name))
			} else {
				fmt.Fprintf(w, "  Install the '%s' memory plugin to ~/.hermes/plugins/\n", name)
			}
		case p.Disabled:
			reason := ""
			if p.DisableReason != "" {
				reason = fmt.Sprintf(" An update turned it off (%s) and a later update retries it.", memoryText(p.DisableReason))
			}
			enable := strings.Replace(installCommand(name), "plugins install ", "plugins enable ", 1)
			fmt.Fprintf(w, "\n  Plugin:    turned off ✗\n  ⚠ Memory provider '%s' is turned off: plugins.disabled lists it, so external memory is off (built-in memory still works).%s Turn it back on with %s.\n", name, reason, enable)
		default:
			fmt.Fprintln(w, "\n  Plugin:    installed ✓")
			if p.Ready != nil && *p.Ready {
				fmt.Fprintln(w, "  Status:    available ✓")
			} else {
				fmt.Fprintln(w, "  Status:    not available ✗")
				missing := false
				for _, field := range p.Fields {
					key, _ := field["env_var"].(string)
					if key == "" || config.ValidateEnvName(key) != nil {
						continue
					}
					if !missing {
						fmt.Fprintln(w, "  Missing:")
						missing = true
					}
					if val, _ := config.GetEnvValue(key); val != "" {
						fmt.Fprintf(w, "    ✓ %s\n", key)
						continue
					}
					fmt.Fprintf(w, "    ✗ %s", key)
					if url, _ := field["url"].(string); url != "" {
						fmt.Fprint(w, "  → "+memoryText(url))
					}
					fmt.Fprintln(w)
				}
				fmt.Fprintln(w, "  Note: systemd/gateway services do not inherit ~/.hermes/.env —")
				fmt.Fprintln(w, "        set any variables above in the service environment.")
			}
		}
	}
	listed := false
	for _, candidate := range all {
		if candidate.Disabled {
			continue
		}
		if !listed {
			fmt.Fprintln(w, "\n  Installed plugins:")
			listed = true
		}
		active := ""
		if candidate.Name == name {
			active = " ← active"
		}
		fmt.Fprintf(w, "    • %s  (%s)%s\n", candidate.Name, candidate.SetupHint(), active)
	}
}
