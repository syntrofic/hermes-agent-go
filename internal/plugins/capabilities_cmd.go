package plugins

import (
	"fmt"
	"sort"
	"strings"
)

// CapabilityRow is one plugin's declared/granted/effective capability view.
type CapabilityRow struct {
	Key      string
	Source   string
	Declared []string
	Granted  []string
	Effective map[string]bool
}

// ListCapabilityRows mirrors cmd_capabilities row collection (no print).
// nameFilter empty → all plugins that declare or hold capabilities; otherwise
// only that plugin (by key/name). ok=false when a named filter matches nothing.
func ListCapabilityRows(home, nameFilter string) (rows []CapabilityRow, found bool) {
	nameFilter = strings.TrimSpace(nameFilter)
	var filterKey string
	if nameFilter != "" {
		hit := FindUser(home, nameFilter)
		if hit == nil {
			return nil, false
		}
		filterKey = hit.Key
		if filterKey == "" {
			filterKey = hit.Name
		}
		nameFilter = hit.Name // also match Name
	}
	found = nameFilter == ""
	for _, e := range DiscoverAll(home) {
		key := e.Key
		if key == "" {
			key = e.Name
		}
		if nameFilter != "" && nameFilter != key && nameFilter != e.Name && filterKey != key && filterKey != e.Name {
			continue
		}
		if nameFilter != "" {
			found = true
		}
		declared := DeclaredCapabilitiesFor(home, key)
		if len(declared) == 0 && key != e.Name {
			declared = DeclaredCapabilitiesFor(home, e.Name)
		}
		entry := PluginEntryConfig(home, key)
		if len(entry) == 0 && key != e.Name {
			entry = PluginEntryConfig(home, e.Name)
		}
		granted := GrantedCapabilities(entry)
		effective := map[string]bool{}
		for id := range capabilityRegistry {
			if PluginCapabilityGranted(entry, id) {
				effective[id] = true
			}
		}
		if nameFilter == "" && len(declared) == 0 && len(effective) == 0 {
			continue
		}
		rows = append(rows, CapabilityRow{
			Key: key, Source: e.Source, Declared: declared, Granted: granted, Effective: effective,
		})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Key < rows[j].Key })
	return rows, found
}

// FormatCapabilities is cmd_capabilities text output (Rich tags stripped).
func FormatCapabilities(rows []CapabilityRow) string {
	if len(rows) == 0 {
		return CapabilitiesListNoneMessage() + "\n"
	}
	var b strings.Builder
	for _, row := range rows {
		b.WriteString(CapabilitiesPluginHeader(row.Key, row.Source))
		b.WriteByte('\n')
		if len(row.Declared) == 0 {
			b.WriteString(CapabilitiesDeclaredNoneLine())
			b.WriteByte('\n')
		}
		grantedSet := map[string]bool{}
		for _, g := range row.Granted {
			grantedSet[g] = true
		}
		for _, cap := range row.Declared {
			b.WriteString(CapabilityDeclaredStatusLine(cap, row.Effective[cap], grantedSet[cap]))
			b.WriteByte('\n')
		}
		var extra []string
		for cap := range row.Effective {
			inDecl := false
			for _, d := range row.Declared {
				if d == cap {
					inDecl = true
					break
				}
			}
			if !inDecl {
				extra = append(extra, cap)
			}
		}
		sort.Strings(extra)
		for _, cap := range extra {
			b.WriteString(CapabilityUndeclaredGrantedLine(cap))
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// FormatCapabilitiesUnknown is the unknown-plugin refuse (plain after rich strip).
func FormatCapabilitiesUnknown(name string) string {
	return fmt.Sprintf("No plugin named '%s'. Run `hermes plugins list` to see the exact names "+
		"(nested plugins use their full key, e.g. web/firecrawl). Bundled plugins can "+
		"only be enabled or disabled. To add one: `hermes plugins install <owner/repo>`.", name)
}
