package skills

import (
	"os"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

// Plugin entries are already disambiguated by the registry, never participate
// in the disk catalog's bare-name resolution and are always read-only.
func pluginEntries(opts ScanOpts, prompt bool) []Entry {
	if opts.SafeMode {
		return nil
	}
	disabled := disabledNames(opts)
	reg := plugins.DiscoverSkills(opts.hermesHome())
	var out []Entry
	for _, name := range reg.Names() {
		if disabled[name] {
			continue
		}
		md := reg[name].Path
		body, err := os.ReadFile(md)
		if err != nil {
			continue
		}
		front, _ := ParseFrontmatter(string(body))
		if !MatchesPlatform(SkillPlatforms(front), opts.Platform) {
			continue
		}
		desc, _ := front["description"].(string)
		if prompt {
			if !MatchesEnvironment(stringList(front["environments"]), opts.getenv) || !MatchesApps(stringList(front["requires_apps"])) || !shouldShow(extractConditions(front), opts.ToolNames, opts.Toolsets, opts.SessionPlatform) {
				continue
			}
			desc = ClipDescription(strings.TrimSpace(desc), opts.descLimit())
		}
		out = append(out, Entry{Name: name, SkillName: name, LoadName: name, Description: desc, Category: "plugin", Path: md, Visible: true, Compatible: true, Status: "unique"})
	}
	return out
}

// ListEntry is the progressive-disclosure form returned by skills_list.
// Uncategorised skills use a null category in the wire representation.
type ListEntry struct {
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Category    *string `json:"category"`
}

func (e ListEntry) CategoryName() string {
	if e.Category == nil {
		return ""
	}
	return *e.Category
}

func ListEntries(opts ScanOpts) []ListEntry { return listEntries(opts, false) }

// AllListEntries includes disabled rows for settings and administration.
func AllListEntries(opts ScanOpts) []ListEntry { return listEntries(opts, true) }
func listEntries(opts ScanOpts, all bool) []ListEntry {
	if all {
		opts.Disabled = []string{}
		opts.PlatformDisabled = map[string][]string{}
	}
	opts = LoadOptsFromConfig(opts)
	disabled := disabledNames(opts)
	var out []ListEntry
	for _, entry := range Scan(opts) {
		if !entry.Visible || entry.LoadName == "" || isDisabledEntry(entry, disabled) {
			continue
		}
		raw, err := os.ReadFile(entry.Path)
		if err != nil {
			continue
		}
		text := []rune(strings.TrimPrefix(string(raw), "\ufeff"))
		front, body := ParseFrontmatter(string(text[:min(4000, len(text))]))
		desc, _ := front["description"].(string)
		if desc == "" {
			for _, line := range strings.Split(body, "\n") {
				line = strings.TrimSpace(line)
				if line != "" && !strings.HasPrefix(line, "#") {
					desc = line
					break
				}
			}
		}
		if chars := []rune(desc); len(chars) > 1024 {
			desc = string(chars[:1021]) + "..."
		}
		row := ListEntry{Name: entry.LoadName, Description: desc}
		if parts := strings.Split(entry.Rel, "/"); len(parts) >= 3 && entry.Tier != TierProject {
			row.Category = &parts[0]
		}
		out = append(out, row)
	}
	for _, entry := range pluginEntries(opts, false) {
		category := "plugin"
		out = append(out, ListEntry{Name: entry.LoadName, Description: entry.Description, Category: &category})
	}
	return out
}

// CommandEntries uses the same visibility decisions as the completion list.
func CommandEntries(opts ScanOpts) []Entry {
	disabled := disabledNames(opts)
	var result []Entry
	for _, e := range Scan(opts) {
		if e.Visible && e.LoadName != "" && !isDisabledEntry(e, disabled) {
			result = append(result, e)
		}
	}
	return append(result, pluginEntries(opts, false)...)
}
