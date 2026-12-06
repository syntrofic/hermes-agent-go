package plugins

import (
	"fmt"
	"sort"
	"strings"
)

// SlashPluginRow is one user-plugin row for /plugins list (fixture; no discover).
type SlashPluginRow struct {
	Name     string
	Version  string
	Source   string // not "bundled" for user rows
	Key      string
	Status   string // enabled / disabled / not enabled / …
	Tools    int
	Hooks    int
	Commands int
	Error    string
}

// SlashPluginsNoneInstalledLines is official empty /plugins glance typography.
func SlashPluginsNoneInstalledLines(pluginsHomeDisplay string, bundledCount int) []string {
	lines := []string{
		"No user plugins installed.",
		"  Install one: hermes plugins install owner/repo",
		fmt.Sprintf("  Or drop a plugin directory into %s/plugins/", strings.TrimRight(pluginsHomeDisplay, "/")),
	}
	if bundledCount > 0 {
		lines = append(lines, fmt.Sprintf("  (%d bundled plugins available — see: hermes plugins list)", bundledCount))
	}
	return lines
}

// SlashPluginsEnableDisableHint is official enable/disable hint line.
func SlashPluginsEnableDisableHint() string {
	return "  Enable/disable: hermes plugins enable/disable <name>"
}

// SlashPluginsBundledMore is official bundled summary when user plugins exist.
func SlashPluginsBundledMore(count int) string {
	return fmt.Sprintf("  (+%d bundled — see: hermes plugins list)", count)
}

// SlashPluginsUserHeader is official "User plugins (N):".
func SlashPluginsUserHeader(count int) string {
	return fmt.Sprintf("User plugins (%d):", count)
}

// FormatSlashPluginRow is one /plugins list body line.
func FormatSlashPluginRow(r SlashPluginRow) string {
	glyph := "○"
	switch r.Status {
	case "enabled":
		glyph = "✓"
	case "disabled":
		glyph = "✗"
	}
	ver := ""
	if r.Version != "" {
		ver = " v" + r.Version
	}
	label := ""
	if r.Status != "enabled" {
		label = " [" + r.Status + "]"
	}
	var bits []string
	if r.Tools > 0 {
		bits = append(bits, fmt.Sprintf("%d tools", r.Tools))
	}
	if r.Hooks > 0 {
		bits = append(bits, fmt.Sprintf("%d hooks", r.Hooks))
	}
	if r.Commands > 0 {
		bits = append(bits, fmt.Sprintf("%d commands", r.Commands))
	}
	detail := ""
	if len(bits) > 0 {
		detail = " (" + strings.Join(bits, ", ") + ")"
	}
	error := ""
	if r.Error != "" {
		error = " — " + r.Error
	}
	return fmt.Sprintf("  %s %s%s%s%s%s", glyph, r.Name, ver, label, detail, error)
}

// FormatSlashPluginsList is official /plugins glance body over fixture rows
// (user plugins only; bundledCount is a summary). No discover_plugins / no manager.
func FormatSlashPluginsList(rows []SlashPluginRow, bundledCount int, pluginsHomeDisplay string) []string {
	if len(rows) == 0 {
		return SlashPluginsNoneInstalledLines(pluginsHomeDisplay, bundledCount)
	}
	sorted := append([]SlashPluginRow(nil), rows...)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Name < sorted[j].Name
	})
	lines := []string{SlashPluginsUserHeader(len(sorted))}
	for _, r := range sorted {
		lines = append(lines, FormatSlashPluginRow(r))
	}
	if bundledCount > 0 {
		lines = append(lines, SlashPluginsBundledMore(bundledCount))
	}
	lines = append(lines, SlashPluginsEnableDisableHint())
	return lines
}

// SlashPluginsSystemError is official system_error typography.
func SlashPluginsSystemError(err string) string {
	return fmt.Sprintf("Plugin system error: %s", err)
}

// SlashPluginsRoute returns list lines when parts are empty; delegates update/
// auto-update to PluginsSlashDispatch. listMutates is false for list.
func SlashPluginsRoute(parts []string, rows []SlashPluginRow, bundledCount int, pluginsHomeDisplay string, autoApply bool, checkHours float64) (lines []string, mutates bool) {
	if len(parts) == 0 {
		return FormatSlashPluginsList(rows, bundledCount, pluginsHomeDisplay), false
	}
	if parts[0] == "update" || parts[0] == "auto-update" || parts[0] == "autoupdate" {
		return PluginsSlashDispatch(parts, autoApply, checkHours)
	}
	// Unknown slash sub-verb: leave as empty non-mutating (CLI has its own surface).
	return nil, false
}

// FilterUserSlashPluginRows drops bundled source rows (official /plugins glance).
func FilterUserSlashPluginRows(rows []SlashPluginRow) (user []SlashPluginRow, bundledCount int) {
	for _, r := range rows {
		if r.Source == "bundled" {
			bundledCount++
			continue
		}
		user = append(user, r)
	}
	return user, bundledCount
}

// LoadedPluginInfo is optional loaded-plugin detail for /plugins row bits
// (tools/hooks/commands/error). Fixture/injected only — no plugin manager.
type LoadedPluginInfo struct {
	Tools    int
	Hooks    int
	Commands int
	Error    string
}

// SlashPluginRowsFromEntries converts already-discovered Entry rows into
// /plugins glance rows: status via Status(), user vs bundled split.
// Does not call DiscoverAll / discover_plugins / plugin manager.
func SlashPluginRowsFromEntries(
	entries []Entry,
	enabled, disabled, active map[string]struct{},
	pluginsRoot string,
	loaded map[string]LoadedPluginInfo,
) (user []SlashPluginRow, bundledCount int) {
	var all []SlashPluginRow
	for _, e := range entries {
		row := SlashPluginRow{
			Name:    e.Name,
			Version: e.Version,
			Source:  e.Source,
			Key:     e.Key,
			Status:  Status(e, enabled, disabled, active, pluginsRoot),
		}
		if info, ok := loaded[e.Name]; ok {
			row.Tools = info.Tools
			row.Hooks = info.Hooks
			row.Commands = info.Commands
			row.Error = info.Error
		} else if info, ok := loaded[e.Key]; ok {
			row.Tools = info.Tools
			row.Hooks = info.Hooks
			row.Commands = info.Commands
			row.Error = info.Error
		}
		all = append(all, row)
	}
	return FilterUserSlashPluginRows(all)
}
