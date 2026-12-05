package plugins

import (
	"fmt"
	"sort"
)

// CatalogPinsBehind is official catalog_pins_behind over fixture sidecar rows
// and an injected catalog name→sha map (no live catalog / no home scan).
// Held --ref installs are skipped. Returns sorted plugin directory names.
func CatalogPinsBehind(rows map[string]map[string]any, catalogSHAByName map[string]string) []string {
	var behind []string
	for name, row := range rows {
		if row == nil {
			continue
		}
		raw, ok := row["catalog"]
		if !ok || !isMap(raw) {
			continue
		}
		block := asStringKeyedMap(raw)
		cname, _ := block["name"].(string)
		if cname == "" {
			continue
		}
		if HeldWithRef(row) {
			continue
		}
		sha, found := catalogSHAByName[cname]
		if !found || sha == "" {
			continue
		}
		if !AtCatalogPin(block, sha) {
			behind = append(behind, name)
		}
	}
	sort.Strings(behind)
	return behind
}


// ReportCatalogUpdatesLines is official report_catalog_updates_after_hermes_update
// print typography for one profile (no marker clear / no write).
func ReportCatalogUpdatesLines(label string, behind []string) []string {
	if len(behind) == 0 {
		return nil
	}
	joined := behind[0]
	for i := 1; i < len(behind); i++ {
		joined += ", " + behind[i]
	}
	return []string{
		fmt.Sprintf("  → %d plugin update(s) from the new catalog in %s: %s", len(behind), label, joined),
		"    apply: hermes plugins update   (or turn on: hermes plugins auto-update on)",
	}
}
