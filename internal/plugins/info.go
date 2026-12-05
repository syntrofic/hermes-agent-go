package plugins

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/version"
)

// FindCatalogEntry is official find_catalog_entry_for_user over the fixture
// catalog only (never load_catalog_live): exact name, else left-core alias.
func FindCatalogEntry(name string) *CatalogEntry {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	entries := LoadCatalog()
	for i := range entries {
		if entries[i].Name == name {
			cp := entries[i]
			return &cp
		}
	}
	if alias := LegacyPluginAlias(name); alias != "" && alias != name {
		for i := range entries {
			if entries[i].Name == alias {
				cp := entries[i]
				return &cp
			}
		}
	}
	return nil
}

func firstRemovedMatch(e CatalogEntry, removed []RemovedEntry) *RemovedEntry {
	if r := MatchRemoved(e.Name, removed); r != nil {
		return r
	}
	return MatchRemoved(e.Repo, removed)
}

// FormatCatalogInfo is official cmd_info catalog body with Rich markup stripped.
// Removed kill-list from fixture LoadRemovedEntries; requires_hermes gate via
// CatalogHermesError. Does not fall back to installed show (caller does).
func FormatCatalogInfo(e CatalogEntry) string {
	var b strings.Builder
	b.WriteByte('\n')
	fmt.Fprintf(&b, "%s [%s]\n", e.Name, e.Tier)
	if e.Description != "" {
		fmt.Fprintf(&b, "%s\n", e.Description)
	}
	b.WriteByte('\n')
	rows := []struct{ label, value string }{
		{"Repo", e.Repo},
		{"Subdir", e.Subdir},
		{"Version", e.Version},
		{"Pinned SHA", e.SHA},
		{"Image", e.Image},
		{"Maintainer", e.Maintainer},
		{"Requires", requiresLine(e.RequiresHermes)},
		{"Platforms", strings.Join(e.Platforms, ", ")},
		{"Docs", e.DocsURL},
	}
	for _, r := range rows {
		if r.value == "" {
			continue
		}
		fmt.Fprintf(&b, "%-12s %s\n", r.label+":", r.value)
	}
	b.WriteByte('\n')
	caps := e.Capabilities
	for _, row := range []struct {
		label string
		items []string
	}{
		{"Tools", caps.ProvidesTools},
		{"Hooks", caps.ProvidesHooks},
		{"Middleware", caps.ProvidesMiddleware},
		{"Env vars", caps.RequiresEnv},
	} {
		items := "(none)"
		if len(row.items) > 0 {
			items = strings.Join(row.items, ", ")
		}
		fmt.Fprintf(&b, "%-12s %s\n", row.label+":", items)
	}
	b.WriteByte('\n')

	if r := firstRemovedMatch(e, LoadRemovedEntries("")); r != nil {
		reason := r.Reason
		if reason == "" {
			reason = "no reason recorded"
		}
		line := "✗ REMOVED from catalog: " + reason
		if r.Date != "" {
			line += " (" + r.Date + ")"
		}
		b.WriteString(line)
		b.WriteByte('\n')
		b.WriteByte('\n')
	}

	if held := CatalogHermesError(e); held != "" {
		fmt.Fprintf(&b, "⚠ %s Update Hermes (`hermes update`) to install it.\n\n", held)
	}
	fmt.Fprintf(&b, "Install:     hermes plugins install %s\n\n", e.Name)
	return b.String()
}

func requiresLine(spec string) string {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return ""
	}
	return "hermes " + spec
}

// CatalogHermesError is official catalog_hermes_error against version.Version.
func CatalogHermesError(e CatalogEntry) string {
	spec := strings.TrimSpace(e.RequiresHermes)
	if spec == "" {
		return ""
	}
	if versionSatisfies(spec, version.Version) {
		return ""
	}
	return fmt.Sprintf("%s needs Hermes %s; this is %s.", e.Name, spec, version.Version)
}

var versionComparatorRE = regexp.MustCompile(`^\s*(>=|<=|==|!=|>|<)\s*(.+?)\s*$`)
var versionSegmentRE = regexp.MustCompile(`^\d+`)

func versionTuple(v string) (tuple [3]int, ok bool) {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	for len(parts) < 3 {
		parts = append(parts, "0")
	}
	for i := 0; i < 3; i++ {
		m := versionSegmentRE.FindString(strings.TrimSpace(parts[i]))
		if m == "" {
			return tuple, false
		}
		n, err := strconv.Atoi(m)
		if err != nil {
			return tuple, false
		}
		tuple[i] = n
	}
	return tuple, true
}

func cmpTuple(a, b [3]int) int {
	for i := 0; i < 3; i++ {
		if a[i] < b[i] {
			return -1
		}
		if a[i] > b[i] {
			return 1
		}
	}
	return 0
}

// versionSatisfies is official plugins_manifest.version_satisfies.
func versionSatisfies(spec, current string) bool {
	cur, ok := versionTuple(current)
	if !ok {
		return true
	}
	for _, clause := range strings.Split(spec, ",") {
		clause = strings.TrimSpace(clause)
		if clause == "" {
			continue
		}
		op, target := ">=", clause
		if m := versionComparatorRE.FindStringSubmatch(clause); m != nil {
			op, target = m[1], m[2]
		}
		tgt, ok := versionTuple(target)
		if !ok {
			continue
		}
		c := cmpTuple(cur, tgt)
		pass := false
		switch op {
		case ">=":
			pass = c >= 0
		case "<=":
			pass = c <= 0
		case "==":
			pass = c == 0
		case "!=":
			pass = c != 0
		case ">":
			pass = c > 0
		case "<":
			pass = c < 0
		}
		if !pass {
			return false
		}
	}
	return true
}
