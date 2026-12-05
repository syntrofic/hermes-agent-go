package plugins

import (
	"encoding/json"
	"fmt"
	"strings"
)

// ListOpts are hermes plugins list CLI filters/formats.
type ListOpts struct {
	Enabled   bool
	User      bool
	NoBundled bool
	Plain     bool
	JSON      bool
}

// Row is one presentation row (official json keys).
type Row struct {
	Name        string `json:"name"`
	Status      string `json:"status"`
	Version     string `json:"version"`
	Description string `json:"description"`
	Source      string `json:"source"`
	Removed     string `json:"removed"`
	// Provenance is the official 2x2 class for default-path sub-rows; omitted from JSON.
	Provenance string `json:"-"`
}

// Filter applies --user/--no-bundled/--enabled (official listing filters).
func Filter(entries []Entry, opts ListOpts, enabled, disabled, active map[string]struct{}, pluginsRoot string) []Entry {
	out := make([]Entry, 0, len(entries))
	for _, e := range entries {
		if opts.User || opts.NoBundled {
			if e.Source == "bundled" {
				continue
			}
		}
		if opts.Enabled {
			if Status(e, enabled, disabled, active, pluginsRoot) != "enabled" {
				continue
			}
		}
		out = append(out, e)
	}
	return out
}

// BuildRows attaches status, Source labels (catalog / git pin / source),
// fixture-only Removed kill-list reasons, and read-only provenance class.
func BuildRows(entries []Entry, enabled, disabled, active map[string]struct{}, pluginsRoot string, meta InstallMetadata, removed []RemovedEntry) []Row {
	rows := make([]Row, 0, len(entries))
	for _, e := range entries {
		rows = append(rows, Row{
			Name:        e.Name,
			Status:      Status(e, enabled, disabled, active, pluginsRoot),
			Version:     e.Version,
			Description: e.Description,
			Source:      SourceLabel(e, pluginsRoot, meta),
			Removed:     RemovedAnnotation(e, pluginsRoot, meta, removed),
			Provenance:  ClassifyProvenance(e.Dir, meta),
		})
	}
	return rows
}

// FormatEmptyInstalled is official non-TTY empty discovery typography
// (Rich [dim] markup stripped).
const FormatEmptyInstalled = "No plugins installed.\nInstall with: hermes plugins install owner/repo\n"

// FormatEmptyFilters is official filtered-empty table path (non-TTY).
const FormatEmptyFilters = "No plugins matched the selected filters.\n"

// Format renders official list output for the given opts.
// When discovery yields zero entries, returns FormatEmptyInstalled even for --json/--plain
// (official early-return before format branches). Removed kill-list reasons come from
// fixture HERMES_PLUGIN_CATALOG/removed.yaml and $HERMES_HOME/cache/plugin-catalog.json
// only (no live fetch). Default (non-json/plain) path emits compact lines plus stripped
// provenance sub-rows (Rich Description-column typography → name column) when Source is
// bare user/git and class is not git, then removed footers and tip footers.
func Format(all []Entry, opts ListOpts, enabled, disabled, active map[string]struct{}, pluginsRoot string, meta InstallMetadata) string {
	if len(all) == 0 {
		return FormatEmptyInstalled
	}
	filtered := Filter(all, opts, enabled, disabled, active, pluginsRoot)
	removed := LoadRemovedEntries(homeFromPluginsRoot(pluginsRoot))
	rows := BuildRows(filtered, enabled, disabled, active, pluginsRoot, meta, removed)
	if opts.JSON {
		b, err := json.MarshalIndent(rows, "", "  ")
		if err != nil {
			return "[]\n"
		}
		return string(b) + "\n"
	}
	if opts.Plain {
		return formatPlain(rows)
	}
	if len(filtered) == 0 {
		return FormatEmptyFilters
	}
	return formatDefault(rows) + FormatRemovedFooters(rows) + defaultFooters()
}

func formatPlain(rows []Row) string {
	var b strings.Builder
	for _, r := range rows {
		// Official: f"{status:12} {source:8} {version:8} {name}"
		fmt.Fprintf(&b, "%-12s %-8s %-8s %s\n", r.Status, r.Source, r.Version, r.Name)
	}
	return b.String()
}

// formatDefault is the non-TTY stand-in for the official Rich table: compact
// plain rows plus provenance sub-rows (markup stripped) when the Source column
// is bare "user"/"git" and the 2x2 class is not "git".
func formatDefault(rows []Row) string {
	var b strings.Builder
	for _, r := range rows {
		fmt.Fprintf(&b, "%-12s %-8s %-8s %s\n", r.Status, r.Source, r.Version, r.Name)
		if showProvenanceSubrow(r.Source, r.Provenance) {
			fmt.Fprintf(&b, "%-12s %-8s %-8s %s\n", "", "", "", "provenance: "+r.Provenance)
		}
	}
	return b.String()
}

func defaultFooters() string {
	return "" +
		"\n" +
		"Compact view: hermes plugins list --plain --no-bundled\n" +
		"Interactive toggle: hermes plugins\n" +
		"Enable/disable: hermes plugins enable/disable <name>\n" +
		"Plugins are opt-in by default — only 'enabled' plugins load.\n"
}
