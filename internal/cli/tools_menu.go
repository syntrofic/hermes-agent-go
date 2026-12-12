package cli

import (
	"bufio"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/observability"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/toolsets"
	"golang.org/x/term"
)

func init() { Register("tools", cmdTools) }
func toolInputFD(c *Ctx) int {
	if f, ok := c.Stdin.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		return int(f.Fd())
	}
	return -1
}
func cmdTools(c *Ctx) int {
	fd := toolInputFD(c)
	// hermes_cli/main_agent_cmds.py applies _require_tty before --summary.
	if fd < 0 {
		fmt.Fprint(c.Stderr, strings.Replace(modelRequiresTTY, "hermes model", "hermes tools", 1))
		return 1
	}
	return configureTools(c, fd)
}
func toolEnv(name string) string { val, _ := config.GetEnvValue(name); return strings.TrimSpace(val) }
func toolPlatforms() []string {
	out := []string{"cli"}
	for _, e := range [][2]string{{"telegram", "TELEGRAM_BOT_TOKEN"}, {"discord", "DISCORD_BOT_TOKEN"}, {"slack", "SLACK_BOT_TOKEN"}, {"whatsapp", "WHATSAPP_ENABLED"}} {
		if toolEnv(e[1]) != "" {
			out = append(out, e[0])
		}
	}
	return out
}
func toolLabel(v *toolsets.View, key string) string {
	for _, row := range v.EffectiveConfigurable() {
		if row[0] == key {
			return row[1]
		}
	}
	return key
}
func toolSetting(cfg *pyval.Map, keys ...string) any { v, _ := config.GetNested(cfg, keys); return v }
func toolSection(cfg *pyval.Map, k string) *pyval.Map {
	if v, ok := cfg.M[k].(*pyval.Map); ok {
		return v
	}
	v := pyval.NewMap()
	cfg.Set(k, v)
	return v
}
func safeToolLabel(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

func configureTools(c *Ctx, fd int) int {
	cfg, err := config.LoadForSave(home.ConfigPath())
	if err != nil {
		return authFailure(c, err)
	}
	w := c.Stdout
	fmt.Fprintln(w)
	platforms := toolPlatforms()
	v := toolsets.NewView(cfg)
	total := len(v.EffectiveConfigurable())
	if boolArg(c, "summary") {
		fmt.Fprintln(w, config.Color("☤ Tool Summary", config.ColorCyan, config.ColorBold))
		fmt.Fprintln(w)
		for _, platform := range platforms {
			keys := v.PlatformTools(cfg, platform, true)
			fmt.Fprintln(w, config.Color("  "+toolsets.Data.Platforms[platform].Label, config.ColorBold)+config.Color(fmt.Sprintf("  (%d/%d)", len(keys), total), config.ColorDim))
			for _, key := range keys.Sorted() {
				fmt.Fprintln(w, config.Color("    ✓ "+safeToolLabel(toolLabel(v, key)), config.ColorGreen))
			}
			if len(keys) == 0 {
				fmt.Fprintln(w, config.Color("    (none enabled)", config.ColorDim))
			}
		}
		fmt.Fprintln(w)
		return 0
	}
	if _, ok := c.Stdin.(*bufio.Reader); !ok {
		c.Stdin = bufio.NewReader(c.Stdin)
	}
	fmt.Fprintln(w, config.Color("☤ Hermes Tool Configuration", config.ColorCyan, config.ColorBold))
	for _, line := range []string{"Enable or disable tools per platform.", "Tools that need API keys will be configured when enabled.", "Guide: https://hermes-agent.nousresearch.com/docs/user-guide/features/tools"} {
		cliPrintInfo(w, line)
	}
	fmt.Fprintln(w)
	for {
		choices := []string{}
		for _, p := range platforms {
			choices = append(choices, fmt.Sprintf("Configure %s  (%d/%d enabled)", toolsets.Data.Platforms[p].Label, len(v.PlatformTools(cfg, p, false)), total))
		}
		add := func(s string) int { choices = append(choices, s); return len(choices) - 1 }
		global, mcp := -1, -1
		if len(platforms) > 1 {
			global = add("Configure all platforms (global)")
		}
		reconfigure := add("Reconfigure an existing tool's provider or API key")
		metrics := add(toolMetricsLabel(cfg))
		if servers, ok := cfg.M["mcp_servers"].(*pyval.Map); ok && len(servers.Keys) > 0 {
			mcp = add("Configure MCP server tools")
		}
		done := add("Done")
		index, ok := toolChoice(c, fd, "Select an option:", choices, 0)
		if !ok || index == done {
			break
		}
		switch index {
		case metrics:
			err = toolMetrics(c, cfg)
		case mcp:
			err = toolMCPMenu(c, fd, cfg)
		case reconfigure:
			err = toolReconfigure(c, fd, cfg, v)
		case global:
			err = toolPlatformMenu(c, fd, cfg, v, platforms)
		default:
			err = toolPlatformMenu(c, fd, cfg, v, platforms[index:index+1])
		}
		if err != nil {
			return authFailure(c, err)
		}
		fmt.Fprintln(w)
	}
	fmt.Fprintln(w)
	cliPrintInfo(w, "Tool configuration saved to "+home.Display()+"/config.yaml")
	cliPrintInfo(w, "Changes take effect on next 'hermes' or gateway restart.")
	fmt.Fprintln(w)
	return 0
}

func toolMetricsLabel(cfg *pyval.Map) string {
	state := "off"
	if toolSetting(cfg, "telemetry", "shared_metrics", "enabled") == true {
		state = "collecting locally"
		if toolSetting(cfg, "telemetry", "shared_metrics", "send") == true {
			state = "sending to Nous"
		}
	}
	return "Configure shared metrics  (" + state + ")"
}

func toolMetrics(c *Ctx, cfg *pyval.Map) error {
	enabled := toolSetting(cfg, "telemetry", "shared_metrics", "enabled") == true
	send := toolSetting(cfg, "telemetry", "shared_metrics", "send") == true
	cliPrintInfo(c.Stdout, "Shared metrics report usage counts and broad platform details. They exclude prompts, files, paths, setting values and error text.")
	answer, ok := setupConfirm(c, "Send shared metrics to Nous?", enabled && send)
	if !ok {
		return nil
	}
	keys := []config.KV{{Key: "telemetry.shared_metrics.enabled", Value: answer}, {Key: "telemetry.shared_metrics.send", Value: answer}, {Key: "telemetry.shared_metrics.offer_version", Value: int64(observability.OfferVersion)}}
	if err := config.WriteConfigKeys(home.ConfigPath(), keys...); err != nil {
		return err
	}
	for _, kv := range keys {
		if err := config.SetNested(cfg, kv.Key, kv.Value); err != nil {
			return err
		}
	}
	return nil
}

func toolPlatformMenu(c *Ctx, fd int, cfg *pyval.Map, v *toolsets.View, platforms []string) error {
	all := len(platforms) > 1
	p := platforms[0]
	label := toolsets.Data.Platforms[p].Label
	if all {
		label = "All platforms"
	}
	before := toolsets.Set{}
	for _, key := range platforms {
		for n := range v.PlatformTools(cfg, key, false) {
			before[n] = true
		}
	}
	var items []skillConfigItem
	var checked []bool
	for _, row := range v.EffectiveConfigurable() {
		key := row[0]
		if slices.Contains(toolsets.Data.ConfigOnly, key) || !toolsets.AllowedForPlatform(key, p) {
			continue
		}
		name := row[1] + "  (" + row[2] + ")"
		if !toolReady(key) {
			name += "  [no API key]"
		}
		items = append(items, skillConfigItem{safeToolLabel(name), []string{key}})
		checked = append(checked, before[key])
	}
	if !skillChecklist(c, fd, "Tools for "+label, items, checked) {
		return nil
	}
	selected := toolsets.Set{}
	changed := false
	for i, item := range items {
		key := item.names[0]
		if checked[i] {
			selected[key] = true
		}
		if checked[i] != before[key] {
			changed = true
		}
	}
	var setup []string
	for _, key := range selected.Sorted() {
		if needsToolSetup(key, cfg) {
			setup = append(setup, key)
		}
	}
	if len(setup) > 0 {
		fmt.Fprintln(c.Stdout)
		fmt.Fprintln(c.Stdout, config.Color(fmt.Sprintf("  Configuring %d selected tool(s):", len(setup)), config.ColorYellow))
		for _, key := range setup {
			cliPrintInfo(c.Stdout, "  • "+toolLabel(v, key))
		}
		cliPrintInfo(c.Stdout, "You can skip any tool you don't need right now.")
		for _, key := range setup {
			if err := chooseToolProvider(c, fd, key, cfg, false); err != nil {
				return err
			}
		}
	} else if !changed {
		msg := "No changes"
		if !all {
			msg += " to " + label
		}
		cliPrintInfo(c.Stdout, msg)
		return nil
	}
	for _, platform := range platforms {
		prev := v.PlatformTools(cfg, platform, false)
		var added, removed []string
		for _, item := range items {
			k := item.names[0]
			if !toolsets.AllowedForPlatform(k, platform) {
				continue
			}
			if selected[k] && !prev[k] {
				added = append(added, k)
			}
			if prev[k] && !selected[k] {
				removed = append(removed, k)
			}
		}
		prefix := "  "
		if all && (len(added) > 0 || len(removed) > 0) {
			cliPrintInfo(c.Stdout, toolsets.Data.Platforms[platform].Label+":")
			prefix = "    "
		}
		slices.Sort(added)
		slices.Sort(removed)
		for _, k := range added {
			fmt.Fprintln(c.Stdout, config.Color(prefix+"+ "+toolLabel(v, k), config.ColorGreen))
		}
		for _, k := range removed {
			fmt.Fprintln(c.Stdout, config.Color(prefix+"- "+toolLabel(v, k), config.ColorRed))
		}
		v.SavePlatformTools(cfg, platform, selected)
	}
	if err := config.SaveConfig(home.ConfigPath(), cfg); err != nil {
		return err
	}
	msg := "  ✓ Saved " + label + " configuration"
	if all {
		msg = "  ✓ Saved configuration for all platforms"
	}
	fmt.Fprintln(c.Stdout, config.Color(msg, config.ColorGreen))
	return nil
}

// Use the same terminal controls as the checklist. The numbered mode also
// supports serial consoles where full-screen drawing is unavailable.
func toolChoice(c *Ctx, fd int, title string, items []string, selected int) (int, bool) {
	if len(items) == 0 {
		return 0, false
	}
	if _, ok := c.Stdin.(*bufio.Reader); !ok {
		c.Stdin = bufio.NewReader(c.Stdin)
	}
	selected = max(0, min(selected, len(items)-1))
	if fd >= 0 && os.Getenv("TERM") != "dumb" {
		if previous, err := term.MakeRaw(fd); err == nil {
			defer term.Restore(fd, previous)
			return rawToolChoice(c, fd, title, items, selected)
		}
	}
	fmt.Fprintln(c.Stdout, config.Color("\n  "+title, config.ColorYellow))
	fmt.Fprintln(c.Stdout, config.Color("  Select by number, Enter to confirm.\n", config.ColorDim))
	for i, label := range items {
		marker := "(○)"
		if i == selected {
			marker = config.Color("(●)", config.ColorGreen)
		}
		fmt.Fprintf(c.Stdout, "  %s %2d. %s\n", marker, i+1, safeToolLabel(label))
	}
	fmt.Fprintln(c.Stdout)
	answer, ok := skillPromptLine(c, config.Color(fmt.Sprintf("  Choice [default %d]: ", selected+1), config.ColorDim))
	if !ok || answer == "q" || answer == "cancel" {
		return 0, false
	}
	n, err := strconv.Atoi(answer)
	if err != nil || n < 1 || n > len(items) {
		return selected, true
	}
	return n - 1, true
}
func rawToolChoice(c *Ctx, fd int, title string, items []string, cursor int) (int, bool) {
	w := c.Stdout
	r := c.Stdin.(*bufio.Reader)
	fmt.Fprint(w, "\x1b[?1049h\x1b[?25l")
	defer fmt.Fprint(w, "\x1b[?25h\x1b[?1049l")
	offset := 0
	for {
		cols, rows, err := term.GetSize(fd)
		if err != nil || cols < 10 || rows < 6 {
			cols, rows = 80, 24
		}
		rows -= 4
		offset = max(0, min(cursor, max(cursor-rows+1, offset)))
		var b strings.Builder
		fmt.Fprintf(&b, "\x1b[2J\x1b[H  %s\r\n  ↑↓ navigate  ENTER confirm  ESC cancel\r\n\r\n", safeToolLabel(title))
		for i := offset; i < min(len(items), offset+rows); i++ {
			mark := "  (○) "
			if i == cursor {
				mark = "→ (●) "
			}
			label := []rune(safeToolLabel(items[i]))
			b.WriteString(mark + string(label[:min(len(label), cols-7)]) + "\r\n")
		}
		fmt.Fprint(w, b.String())
		key, err := r.ReadByte()
		if err != nil {
			return 0, false
		}
		if key == 27 {
			if !skillInputReady(fd, r) {
				return 0, false
			}
			prefix, err := r.ReadByte()
			if err != nil || (prefix != '[' && prefix != 'O') || !skillInputReady(fd, r) {
				return 0, false
			}
			code, err := r.ReadByte()
			if err != nil {
				return 0, false
			}
			if code == 'A' {
				key = 'k'
			} else if code == 'B' {
				key = 'j'
			} else {
				continue
			}
		}
		switch key {
		case 'k':
			cursor = (cursor + len(items) - 1) % len(items)
		case 'j':
			cursor = (cursor + 1) % len(items)
		case '\r', '\n', ' ':
			return cursor, true
		case 'q', 3, 4:
			return 0, false
		}
	}
}
