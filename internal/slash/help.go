package slash

import (
	"strings"
)

const (
	helpHeaderDefault = "(^_^)? Available Commands"
	helpUsageSuffix   = "{description} (usage: /{command} {args})"
	helpAliasSuffix   = "{description} (alias for /{command})"
	helpTipLine       = "Tip: /help skills lists skill commands · /help <text> filters · Ctrl+P opens the command palette"
	helpMultiline     = `Multi-line: Ctrl+J, Alt+Enter, or \\+Enter for a new line`
	helpDraft         = "Draft editor: Ctrl+G (Alt+G in VSCode/Cursor)"
	helpPaste         = "Paste image: Alt+V (or /paste)"
	helpNoSkills      = "No skill commands installed."
	helpSkillHeader   = "Skill Commands"
	helpFiltered      = "Filtered by '{query}' — run /help for the full list."
	helpBoxWidth      = 55
	helpCmdWidth      = 15
)

func renderHelp(arg string, skills map[string]string) string {
	arg = strings.TrimSpace(arg)
	if strings.EqualFold(arg, "skills") || strings.EqualFold(arg, "skill") {
		var b strings.Builder
		b.WriteByte('\n')
		if len(skills) == 0 {
			b.WriteString("  " + helpNoSkills + "\n")
		} else {
			b.WriteString("  ⚡ " + helpSkillHeader + " (" + itoa(len(skills)) + " installed):\n")
			names := sortedKeys(skills)
			for _, cmd := range names {
				b.WriteString("    " + padRight(cmd, 22) + " - " + skills[cmd] + "\n")
			}
		}
		b.WriteByte('\n')
		return b.String()
	}

	query := strings.ToLower(arg)
	header := helpHeaderDefault
	if len(header) > helpBoxWidth {
		header = header[:helpBoxWidth]
	}

	var b strings.Builder
	b.WriteByte('\n')
	rule := "+" + strings.Repeat("-", helpBoxWidth) + "+"
	b.WriteString(rule + "\n")
	b.WriteString("|" + center(header, helpBoxWidth) + "|\n")
	b.WriteString(rule + "\n")

	byCat := map[string][][2]string{}
	var catOrder []string
	for _, cmd := range registry {
		if cmd.GatewayOnly {
			continue
		}
		desc := cmd.Description
		if cmd.ArgsHint != "" {
			desc = strings.NewReplacer("{description}", desc, "{command}", cmd.Name, "{args}", cmd.ArgsHint).Replace(helpUsageSuffix)
		}
		if _, ok := byCat[cmd.Category]; !ok {
			catOrder = append(catOrder, cmd.Category)
		}
		byCat[cmd.Category] = append(byCat[cmd.Category], [2]string{"/" + cmd.Name, desc})
		for _, alias := range cmd.Aliases {
			ad := strings.NewReplacer("{description}", cmd.Description, "{command}", cmd.Name).Replace(helpAliasSuffix)
			byCat[cmd.Category] = append(byCat[cmd.Category], [2]string{"/" + alias, ad})
		}
	}

	subOf := map[string]string{}
	for _, g := range helpSessionSubgroups {
		for _, n := range g.Names {
			subOf["/"+n] = g.Title
		}
	}

	writeSection := func(title string, rows [][2]string) {
		printed := false
		for _, row := range rows {
			cmd, desc := row[0], row[1]
			if query != "" && !strings.Contains(strings.ToLower(cmd), query) && !strings.Contains(strings.ToLower(desc), query) {
				continue
			}
			if !printed {
				b.WriteString("\n  ── " + title + " ──\n")
				printed = true
			}
			b.WriteString("    " + padRight(cmd, helpCmdWidth) + " - " + desc + "\n")
		}
	}

	for _, category := range catOrder {
		commands := byCat[category]
		if category != "Session" {
			writeSection(category, commands)
			continue
		}
		buckets := map[string][][2]string{"Session": nil}
		var subTitles []string
		for _, g := range helpSessionSubgroups {
			buckets[g.Title] = nil
			subTitles = append(subTitles, g.Title)
		}
		for _, row := range commands {
			key := subOf[row[0]]
			if key == "" {
				key = "Session"
			}
			buckets[key] = append(buckets[key], row)
		}
		writeSection("Session", buckets["Session"])
		for _, title := range subTitles {
			writeSection(title, buckets[title])
		}
	}

	if query != "" {
		if len(skills) > 0 {
			var matched []string
			for cmd, desc := range skills {
				if strings.Contains(strings.ToLower(cmd), query) || strings.Contains(strings.ToLower(desc), query) {
					matched = append(matched, cmd)
				}
			}
			if len(matched) > 0 {
				sortStrings(matched)
				b.WriteString("\n  ⚡ " + helpSkillHeader + " (matching '" + arg + "'):\n")
				for _, cmd := range matched {
					b.WriteString("    " + padRight(cmd, 22) + " - " + skills[cmd] + "\n")
				}
			}
		}
		b.WriteString("\n  " + strings.ReplaceAll(helpFiltered, "{query}", arg) + "\n\n")
		return b.String()
	}

	b.WriteString("\n  " + helpTipLine + "\n")
	b.WriteString("  " + helpMultiline + "\n")
	b.WriteString("  " + helpDraft + "\n")
	b.WriteString("  " + helpPaste + "\n\n")
	return b.String()
}

func center(s string, width int) string {
	if len(s) >= width {
		return s[:width]
	}
	pad := width - len(s)
	left := pad / 2
	return strings.Repeat(" ", left) + s + strings.Repeat(" ", pad-left)
}

func padRight(s string, width int) string {
	if len(s) >= width {
		return s
	}
	return s + strings.Repeat(" ", width-len(s))
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sortStrings(keys)
	return keys
}

func sortStrings(s []string) {
	// insertion is fine for small skill lists; use std sort
	for i := 1; i < len(s); i++ {
		j := i
		for j > 0 && s[j-1] > s[j] {
			s[j-1], s[j] = s[j], s[j-1]
			j--
		}
	}
}
