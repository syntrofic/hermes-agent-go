package plugins

import (
	"fmt"
	"regexp"
	"strings"
)

var fullGitSHARe = regexp.MustCompile(`(?i)^[0-9a-f]{40}$`)

// FeedFetchFunc is an injectable feed fetcher (tests only — never default network).
type FeedFetchFunc func(url string) (string, error)

// LSRemoteFunc is an injectable ls-remote (tests only — never runs git).
type LSRemoteFunc func(source string) (string, error)

// CatalogProbeResult is an injected catalog lookup (no live catalog / no network).
type CatalogProbeResult struct {
	RemovedReason  string // non-empty → removed from catalog
	EntryFound     bool
	EntrySHA       string
	RequiresHermes string
}

// CatalogProbeFunc is optional; when nil and the row is catalog-backed,
// CheckProvenanced uses the official "catalog entry is unavailable" reason.
type CatalogProbeFunc func(catalogName, repoHint string, allowRemoved bool) CatalogProbeResult

// CheckProvenancedOpts holds injectable deps for check_provenanced.
type CheckProvenancedOpts struct {
	Fetch                FeedFetchFunc
	LSRemote             LSRemoteFunc
	InstalledVersion     string
	HasInstalledVersion  bool
	CatalogProbe         CatalogProbeFunc
}

// CheckProvenanced is official check_provenanced over fixture LocalProvenance
// with injected fetch / ls_remote / catalog probe. Never opens the network,
// never runs git, never writes sidecar.
func CheckProvenanced(prov LocalProvenance, opts CheckProvenancedOpts) CheckResult {
	row := prov.Row
	if row == nil {
		row = map[string]any{}
	}

	catalogValue := row["catalog"]
	catalog := map[string]any{}
	if isMap(catalogValue) {
		catalog = asStringKeyedMap(catalogValue)
	}
	catalogName := ""
	if n, ok := catalog["name"].(string); ok && strings.TrimSpace(n) != "" {
		catalogName = strings.TrimSpace(n)
	} else if n, ok := row["catalog_name"].(string); ok && strings.TrimSpace(n) != "" {
		catalogName = strings.TrimSpace(n)
	}

	if catalogName != "" {
		result := CheckResult{Name: prov.Name, Klass: "catalog"}
		if rev, ok := row["revision"].(string); ok {
			result.Current = strings.TrimSpace(rev)
		}
		allowRemoved := false
		if b, ok := row["allow_removed"].(bool); ok && b {
			allowRemoved = true
		}
		repoHint := ""
		if r, ok := catalog["repo"].(string); ok && strings.TrimSpace(r) != "" {
			repoHint = strings.TrimSpace(r)
		} else if s, ok := row["source"].(string); ok {
			repoHint = strings.SplitN(s, "#", 2)[0]
		}
		if opts.CatalogProbe == nil {
			// No live catalog fetch — official unavailable typography.
			result.Reason = "catalog entry is unavailable; installed pin retained"
			return result
		}
		probe := opts.CatalogProbe(catalogName, repoHint, allowRemoved)
		if !allowRemoved && probe.RemovedReason != "" {
			result.Reason = "removed from catalog: " + probe.RemovedReason
			return result
		}
		if !probe.EntryFound {
			result.Reason = "catalog entry is unavailable; installed pin retained"
			return result
		}
		result.Latest = probe.EntrySHA
		avail := result.Current != probe.EntrySHA
		result.UpdateAvailable = &avail
		result.MinHermes = strings.TrimSpace(probe.RequiresHermes)
		return result
	}

	result := CheckLocalProvenance(prov)
	if result.Reason != "" || result.NeedsTrusting != "" {
		return result
	}

	saved := ""
	hasSaved := false
	if v, ok := row["update_url"]; ok && v != nil {
		if s, ok := v.(string); ok {
			s = strings.TrimSpace(s)
			if s != "" {
				saved = s
				hasSaved = true
			}
		}
	}

	if hasSaved {
		if opts.Fetch == nil {
			result.Reason = "feed fetch failed: fetch not configured"
			return result
		}
		feedText, err := opts.Fetch(saved)
		if err != nil {
			result.Reason = fmt.Sprintf("feed fetch failed: %v", err)
			return result
		}
		feed, err := ParseFeedYML(feedText)
		if err != nil {
			result.Reason = fmt.Sprintf("feed unparseable: %v", err)
			return result
		}
		if ver, ok := feed["version"].(string); ok {
			result.Latest = ver
		}
		if mh, ok := feed["min_hermes"].(string); ok {
			result.MinHermes = mh
		}
		feedGit := ""
		if arts, ok := feed["artifacts"].(map[string]any); ok {
			if g, ok := arts["git"].(string); ok {
				feedGit = g
			}
		}
		if feedGit != "" && fullGitSHARe.MatchString(feedGit) {
			if result.Current == "" || !fullGitSHARe.MatchString(result.Current) {
				result.UpdateAvailable = nil
				result.Reason = "feed declares a git sha but the install records no full revision sha to compare"
				return result
			}
			result.Latest = strings.ToLower(feedGit)
			avail := strings.ToLower(feedGit) != strings.ToLower(result.Current)
			result.UpdateAvailable = &avail
			return result
		}
		if !opts.HasInstalledVersion {
			result.UpdateAvailable = nil
			result.Reason = fmt.Sprintf(
				"feed declares version %s but the installed plugin.yaml records no version to compare",
				pyQuote(result.Latest),
			)
			return result
		}
		installed := strings.TrimSpace(opts.InstalledVersion)
		result.Current = installed
		newer, known := VersionIsNewer(result.Latest, installed)
		if !known {
			result.UpdateAvailable = nil
			result.Reason = fmt.Sprintf(
				"cannot compare feed version %s with installed version %s",
				pyQuote(result.Latest), pyQuote(installed),
			)
			return result
		}
		result.UpdateAvailable = &newer
		return result
	}

	source := ""
	if s, ok := row["source"].(string); ok {
		source = s
	}
	if source == "" {
		result.Reason = "no recorded source"
		return result
	}
	if opts.LSRemote == nil {
		result.Reason = "ls-remote failed: ls-remote not configured"
		return result
	}
	head, err := opts.LSRemote(source)
	if err != nil {
		result.Reason = fmt.Sprintf("ls-remote failed: %v", err)
		return result
	}
	result.Latest = head
	avail := head != "" && head != result.Current
	result.UpdateAvailable = &avail
	return result
}

// CheckUpdateRow is one non-TTY check-updates table row.
type CheckUpdateRow struct {
	Name    string
	Class   string
	Current string
	Latest  string
	Status  string
}

// FormatCheckUpdateRow assembles official check-updates columns (Rich stripped).
func FormatCheckUpdateRow(r CheckResult, held string) CheckUpdateRow {
	latest := r.Latest
	if latest == "" {
		latest = "-"
	}
	return CheckUpdateRow{
		Name:    r.Name,
		Class:   r.Klass,
		Current: FormatCheckUpdateCurrent(r.Current),
		Latest:  latest,
		Status:  FormatCheckUpdateStatus(r, held),
	}
}

// FormatCheckUpdateTable is a plain-text multi-row check-updates body + footer.
func FormatCheckUpdateTable(rows []CheckUpdateRow) string {
	var b strings.Builder
	b.WriteString("Plugin updates\n")
	for _, row := range rows {
		fmt.Fprintf(&b, "%s\t%s\t%s\t%s\t%s\n", row.Name, row.Class, row.Current, row.Latest, strings.ReplaceAll(row.Status, "\n", " | "))
	}
	b.WriteString(CheckUpdatesFooter())
	b.WriteByte('\n')
	return b.String()
}
