package plugins

import (
	"encoding/json"
	"fmt"
	"strings"
)

// SearchResultJSON is one official --json result row (entry.to_dict + needs_newer_hermes).
// Official needs_newer_hermes is the catalog_hermes_error string, or null when satisfied.
type SearchResultJSON struct {
	CatalogEntry
	NeedsNewerHermes any `json:"needs_newer_hermes"`
}

// SearchJSON is official cmd_search --json envelope.
type SearchJSON struct {
	Query   string             `json:"query"`
	Results []SearchResultJSON `json:"results"`
}

// FormatSearchEmptyMatched is official non-TTY no-match with a query.
func FormatSearchEmptyMatched(term string) string {
	return fmt.Sprintf("No catalog entries matched '%s'\n", term)
}

// FormatSearchEmptyCatalog is official non-TTY empty catalog (no query).
const FormatSearchEmptyCatalog = "No catalog entries available.\n"

// FormatSearchFooter is official post-table tip (Rich markup stripped).
const FormatSearchFooter = "Details: hermes plugins info <name>    Install: hermes plugins install <name>\n"

// FormatSearch renders official search/browse output. Catalog is fixture-only
// (HERMES_PLUGIN_CATALOG); live fetch leftover. needs_newer_hermes uses CatalogHermesError
// (string or null) — same versionSatisfies gate as plugins info (P13a).
func FormatSearch(term string, jsonOut bool) string {
	matches := SortCatalogBrowse(FilterCatalog(LoadCatalog(), term))
	if jsonOut {
		results := make([]SearchResultJSON, 0, len(matches))
		for _, e := range matches {
			var newer any
			if held := CatalogHermesError(e); held != "" {
				newer = held
			}
			results = append(results, SearchResultJSON{CatalogEntry: e, NeedsNewerHermes: newer})
		}
		b, err := json.MarshalIndent(SearchJSON{Query: term, Results: results}, "", "  ")
		if err != nil {
			return "{}\n"
		}
		return string(b) + "\n"
	}
	if len(matches) == 0 {
		if strings.TrimSpace(term) != "" {
			return FormatSearchEmptyMatched(term)
		}
		return FormatSearchEmptyCatalog
	}
	var b strings.Builder
	b.WriteByte('\n')
	for _, e := range matches {
		desc := e.Description
		if len(desc) > 60 {
			desc = desc[:57] + "..."
		}
		name := e.Name
		if CatalogHermesError(e) != "" {
			// Official Rich yellow subtitle stripped: "needs Hermes <spec>"
			name = e.Name + "\nneeds Hermes " + strings.TrimSpace(e.RequiresHermes)
		}
		fmt.Fprintf(&b, "%-20s %-10s %-10s %-40s %-16s %s\n",
			name, e.Category, e.Tier, truncPad(desc, 40), PinLabel(e), CapabilityCounts(e))
	}
	b.WriteByte('\n')
	b.WriteString(FormatSearchFooter)
	return b.String()
}

func truncPad(s string, n int) string {
	if len(s) > n {
		return s
	}
	return s
}
