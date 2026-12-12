package cli

import (
	"bufio"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/rich"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// Stable order from hermes_cli.skills_config.PLATFORMS (api_server excluded).
var skillConfigPlatforms = []struct{ key, label string }{
	{"", "All platforms (global default)"}, {"cli", "🖥️  CLI"}, {"telegram", "📱 Telegram"},
	{"discord", "💬 Discord"}, {"slack", "💼 Slack"}, {"whatsapp", "📱 WhatsApp"},
	{"whatsapp_cloud", "📱 WhatsApp Business (Cloud)"}, {"signal", "📡 Signal"},
	{"bluebubbles", "💙 BlueBubbles"}, {"email", "📧 Email"}, {"mattermost", "💬 Mattermost"},
	{"matrix", "💬 Matrix"}, {"webhook", "🔗 Webhook"}, {"cron", "⏰ Cron"},
}

type skillConfigItem struct {
	label string
	names []string
}

func skillConfigItems(entries []skills.ListEntry, byCategory bool) []skillConfigItem {
	var items []skillConfigItem
	categories := map[string]map[string]bool{}
	for _, e := range entries {
		cat := e.CategoryName()
		if cat == "" {
			cat = "uncategorized"
		}
		if byCategory {
			if categories[cat] == nil {
				categories[cat] = map[string]bool{}
			}
			categories[cat][e.Name] = true
		} else {
			desc := []rune(e.Description)
			label := fmt.Sprintf("%s  (%s)  —  %s", e.Name, cat, string(desc[:min(55, len(desc))]))
			items = append(items, skillConfigItem{label, []string{e.Name}})
		}
	}
	for _, cat := range slices.Sorted(maps.Keys(categories)) {
		names := slices.Sorted(maps.Keys(categories[cat]))
		items = append(items, skillConfigItem{fmt.Sprintf("%s (%d skills)", cat, len(names)), names})
	}
	for i := range items {
		// Skill descriptions and names may originate in untrusted bundles.
		items[i].label = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, items[i].label)
	}
	return items
}

func configureSkills(c *Ctx, fd int) int {
	w := c.Stdout
	opts := skills.LoadOptsFromConfig(skills.DefaultScanOpts())
	all := opts
	all.Disabled = []string{}
	all.PlatformDisabled = map[string][]string{}
	entries := skills.ListEntries(all)
	if len(entries) == 0 {
		fmt.Fprintln(w, config.Color("  No skills installed.", config.ColorDim))
		return 0
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, config.Color("  Configure skills for:", config.ColorBold))
	for i, p := range skillConfigPlatforms {
		fmt.Fprintf(w, "  %d. %s\n", i+1, p.label)
	}
	fmt.Fprintln(w)
	prompt := config.Color("  Select [1]: ", config.ColorYellow)
	answer, ok := skillPromptLine(c, prompt)
	if !ok {
		return 0
	}
	selection, _ := strconv.Atoi(answer)
	platform, label := "", "All platforms"
	if selection > 1 && selection <= len(skillConfigPlatforms) {
		selected := skillConfigPlatforms[selection-1]
		platform, label = selected.key, selected.label
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, config.Color("  Configure for: "+label, config.ColorDim))
	fmt.Fprint(w, "\n  1. Toggle individual skills\n  2. Toggle by category\n\n")
	answer, ok = skillPromptLine(c, prompt)
	if !ok {
		return 0
	}
	category := answer == "2"
	title := "Skills for " + label
	if category {
		title = "Categories — toggle entire categories"
	}
	items := skillConfigItems(entries, category)
	opts.SessionPlatform = platform
	if platform == "" {
		opts.PlatformDisabled = nil
	}
	disabled := map[string]bool{}
	for _, name := range skills.DisabledNames(opts) {
		disabled[name] = true
	}
	checked := make([]bool, len(items))
	for i, item := range items {
		for _, name := range item.names {
			if !disabled[name] {
				checked[i] = true
				break
			}
		}
	}
	if !skillChecklist(c, fd, title, items, checked) {
		fmt.Fprintln(w, config.Color("  No changes.", config.ColorDim))
		return 0
	}
	next := map[string]bool{}
	if category {
		next = maps.Clone(disabled)
	}
	for i, item := range items {
		for _, name := range item.names {
			if checked[i] {
				delete(next, name)
			} else {
				next[name] = true
			}
		}
	}
	if maps.Equal(disabled, next) {
		fmt.Fprintln(w, config.Color("  No changes.", config.ColorDim))
		return 0
	}
	if err := saveDisabledSkills(next, platform); err != nil {
		fmt.Fprintln(c.Stderr, "Error:", err)
		return 1
	}
	fmt.Fprintln(w, config.Color(fmt.Sprintf("✓ Saved: %d enabled, %d disabled (%s).", len(entries)-len(next), len(next), label), config.ColorGreen))
	return 0
}

func saveDisabledSkills(disabled map[string]bool, platform string) error {
	path := home.ConfigPath()
	cfg, err := config.LoadForSave(path)
	if err != nil {
		return err
	}
	key := "skills.disabled"
	if platform != "" {
		key = "skills.platform_disabled." + platform
	}
	values := []any{}
	for _, name := range slices.Sorted(maps.Keys(disabled)) {
		if !skills.EssentialSkills[name] {
			values = append(values, name)
		}
	}
	if err := config.SetNested(cfg, key, values); err != nil {
		return err
	}
	return config.SaveConfig(path, cfg)
}

func skillChecklist(c *Ctx, fd int, title string, items []skillConfigItem, checked []bool) bool {
	if fd < 0 || os.Getenv("TERM") == "dumb" {
		return numberedSkillChecklist(c, title, items, checked)
	}
	previous, err := term.MakeRaw(fd)
	if err != nil {
		return numberedSkillChecklist(c, title, items, checked)
	}
	defer term.Restore(fd, previous)
	w := c.Stdout
	fmt.Fprint(w, "\x1b[?1049h\x1b[?25l")
	defer fmt.Fprint(w, "\x1b[?25h\x1b[?1049l")
	r := c.Stdin.(*bufio.Reader)
	cursor, offset := 0, 0
	for {
		width, height, err := term.GetSize(fd)
		if err != nil || width <= 1 || height <= 4 {
			width, height = 80, 24
		}
		rows := height - 4
		offset = max(0, min(cursor, max(cursor-rows+1, offset)))
		drawSkillChecklist(w, title, items, checked, width, rows, cursor, offset)
		key, err := r.ReadByte()
		if err != nil {
			return false
		}
		if key == 27 {
			// A lone Escape cancels. Allow the rest of a cursor-key sequence
			// to arrive across terminal reads before treating it as Escape.
			if !skillInputReady(fd, r) {
				return false
			}
			prefix, err := r.ReadByte()
			if err != nil || prefix != '[' && prefix != 'O' || !skillInputReady(fd, r) {
				return false
			}
			key, err = r.ReadByte()
			if err != nil {
				return false
			}
			switch key {
			case 'A':
				key = 'k'
			case 'B':
				key = 'j'
			default:
				continue
			}
		}
		switch key {
		case 'k':
			cursor = (cursor + len(items) - 1) % len(items)
		case 'j':
			cursor = (cursor + 1) % len(items)
		case ' ':
			checked[cursor] = !checked[cursor]
		case '\n', '\r':
			return true
		case 'q', 3, 4:
			return false
		}
	}
}

func skillInputReady(fd int, r *bufio.Reader) bool {
	if r.Buffered() > 0 {
		return true
	}
	n, err := unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}, 70)
	return err == nil && n > 0
}

func drawSkillChecklist(w io.Writer, title string, items []skillConfigItem, checked []bool, width, rows, cursor, offset int) {
	var b strings.Builder
	b.WriteString("\x1b[H\x1b[2J")
	write := func(s string) {
		cells := 0
		for _, r := range s {
			cells += rich.CellLen(string(r))
			if cells >= width {
				break
			}
			b.WriteRune(r)
		}
		b.WriteString("\r\n")
	}
	write("  " + title)
	write("  ↑↓ navigate  SPACE toggle  ENTER confirm  ESC cancel")
	write("")
	for i := offset; i < min(len(items), offset+rows); i++ {
		mark, cursorMark := " ", " "
		if checked[i] {
			mark = "✓"
		}
		if i == cursor {
			cursorMark = "→"
		}
		write(" " + cursorMark + " [" + mark + "] " + items[i].label)
	}
	io.WriteString(w, b.String())
}

func numberedSkillChecklist(c *Ctx, title string, items []skillConfigItem, checked []bool) bool {
	fmt.Fprintln(c.Stdout, config.Color("\n  "+title, config.ColorYellow))
	fmt.Fprintln(c.Stdout, config.Color("  Toggle by number, Enter to confirm.\n", config.ColorDim))
	for {
		for i, item := range items {
			mark := "[ ]"
			if checked[i] {
				mark = config.Color("[✓]", config.ColorGreen)
			}
			fmt.Fprintf(c.Stdout, "  %s %2d. %s\n", mark, i+1, item.label)
		}
		fmt.Fprintln(c.Stdout)
		s, ok := skillPromptLine(c, config.Color("  Toggle # (or Enter to confirm): ", config.ColorDim))
		if !ok || s == "q" {
			return false
		}
		if s == "" {
			return true
		}
		if n, err := strconv.Atoi(s); err == nil && n > 0 && n <= len(items) {
			checked[n-1] = !checked[n-1]
		}
		fmt.Fprintln(c.Stdout)
	}
}
