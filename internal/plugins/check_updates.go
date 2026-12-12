package plugins

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/rich"
	"github.com/syntrofic/hermes-agent-go/internal/version"
)

// DiscProvenance is one installed plugin's provenance for check-updates.
type DiscProvenance struct {
	Local LocalProvenance
	Path  string
}

// PluginsProvenance is official plugins_provenance over home/plugins.
func PluginsProvenance(home string) []DiscProvenance {
	root := UserPluginsDir(home)
	meta := ReadInstallMetadata(home)
	st, err := os.Lstat(root)
	if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	ents, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range ents {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") && !skippedDir(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	var out []DiscProvenance
	for _, name := range names {
		dir := filepath.Join(root, name)
		if !IsPluginDir(dir) {
			continue
		}
		klass := ClassifyProvenance(dir, meta)
		var row map[string]any
		if meta != nil {
			row = meta[name]
		}
		claimed, hasClaimed := ClaimedUpdateURLFromManifest(readPluginManifest(dir))
		out = append(out, DiscProvenance{
			Path: dir,
			Local: LocalProvenance{
				Name:             name,
				Klass:            klass,
				Row:              row,
				ClaimedUpdateURL: claimed,
				HasClaimedURL:    hasClaimed,
			},
		})
	}
	return out
}

// RunChecksOpts injects network deps; nil Fetch/LSRemote → catalog/git probes stay local-only.
type RunChecksOpts struct {
	Fetch    FeedFetchFunc
	LSRemote LSRemoteFunc
}

// RunChecks is official run_checks for the user plugins dir (pip entry-points
// skipped — hermes-agent-go does not load Python plugin distributions).
func RunChecks(home string, opts RunChecksOpts) []CheckResult {
	var out []CheckResult
	for _, p := range PluginsProvenance(home) {
		r := CheckProvenanced(p.Local, CheckProvenancedOpts{
			Fetch:    opts.Fetch,
			LSRemote: opts.LSRemote,
		})
		out = append(out, r)
	}
	return out
}

// FormatCheckUpdatesJSON is --json output with official key order.
func FormatCheckUpdatesJSON(results []CheckResult) string {
	if len(results) == 0 {
		return "[]\n"
	}
	var b strings.Builder
	b.WriteString("[\n")
	for i, r := range results {
		if i > 0 {
			b.WriteString(",\n")
		}
		b.WriteString(indentCheckJSON(r))
	}
	b.WriteString("\n]\n")
	return b.String()
}

func indentCheckJSON(r CheckResult) string {
	// Official to_json key order.
	m := r.ToJSON()
	keys := []string{"name", "class", "current", "latest", "update_available", "needs_fixing", "min_hermes", "reason"}
	var b strings.Builder
	b.WriteString("  {\n")
	for i, k := range keys {
		jb, _ := json.Marshal(m[k])
		b.WriteString("    ")
		b.WriteString(strconv.Quote(k))
		b.WriteString(": ")
		b.Write(jb)
		if i+1 < len(keys) {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	b.WriteString("  }")
	return b.String()
}

// FormatCheckUpdatesTable is the Rich table + footer for cmd_check_updates.
func FormatCheckUpdatesTable(results []CheckResult) string {
	t := &rich.Table{
		Title: CheckUpdatesTableTitle,
		Columns: []rich.Column{
			{Header: "Name", Style: "bold"},
			{Header: "Class", Style: "dim"},
			{Header: "Current"},
			{Header: "Latest"},
			{Header: "Status"},
		},
	}
	for _, r := range results {
		held := ""
		if r.UpdateAvailable != nil && *r.UpdateAvailable && r.MinHermes != "" {
			held = HeldForNewerHermes(r.MinHermes, version.Version)
		}
		status := formatCheckUpdateStatusMarkup(r, held)
		latest := r.Latest
		if latest == "" {
			latest = "-"
		}
		t.Rows = append(t.Rows, []string{
			r.Name,
			r.Klass,
			FormatCheckUpdateCurrent(r.Current),
			latest,
			status,
		})
	}
	var b strings.Builder
	b.WriteByte('\n')
	b.WriteString(t.Render(rich.Width()))
	b.WriteByte('\n')
	footer := rich.Print("[dim]"+CheckUpdatesFooter()+"[/dim]", rich.Width())
	b.WriteString(strings.TrimRight(footer, "\n"))
	b.WriteByte('\n')
	return b.String()
}

func formatCheckUpdateStatusMarkup(r CheckResult, held string) string {
	if r.NeedsTrusting != "" {
		return "[red]needs fixing[/red]\n[dim]" + escapeRich(r.NeedsTrusting) + "[/dim]"
	}
	if r.UpdateAvailable != nil && *r.UpdateAvailable {
		if held != "" {
			return "[yellow]update available after updating Hermes[/yellow]\n[dim]" + escapeRich(held) + "[/dim]"
		}
		return "[green]update available[/green]"
	}
	if r.UpdateAvailable != nil && !*r.UpdateAvailable {
		return "[dim]up to date[/dim]"
	}
	reason := r.Reason
	if reason == "" {
		return "[yellow]unknown[/yellow]\n[dim][/dim]"
	}
	return "[yellow]unknown[/yellow]\n[dim]" + escapeRich(reason) + "[/dim]"
}

func escapeRich(s string) string {
	return strings.ReplaceAll(s, "[", "\\[")
}
