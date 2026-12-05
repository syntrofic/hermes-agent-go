package plugins

import "strings"

// CatalogInstallRecordFromBlock builds the official read_catalog_sidecar shape
// from a catalog block (fixture-friendly; no disk read, no migrate/write).
func CatalogInstallRecordFromBlock(block map[string]any) map[string]any {
	if block == nil {
		return nil
	}
	name := strings.TrimSpace(asString(block["name"]))
	if name == "" {
		return nil
	}
	tier := strings.TrimSpace(asString(block["tier"]))
	if tier == "" {
		tier = "community"
	}
	sha := strings.ToLower(strings.TrimSpace(asString(block["sha"])))
	pin := strings.TrimSpace(asString(block["pin"]))
	return map[string]any{
		"catalog_name": name,
		"repo":         asString(block["repo"]),
		"sha":          sha,
		"tier":         tier,
		"pin":          pin,
	}
}

// CatalogRowFields is official catalog_row_fields for one installed-plugin row:
// catalog_name/tier/installed_sha, and when pins has the entry, catalog_sha /
// catalog_version / update_available. Sidecar is the read_catalog_sidecar shape
// (pass CatalogInstallRecordFromBlock for fixtures). No git, no writes, no live fetch.
func CatalogRowFields(sidecar map[string]any, pins, versions map[string]string) map[string]any {
	if sidecar == nil {
		return map[string]any{}
	}
	name := strings.TrimSpace(asString(sidecar["catalog_name"]))
	if name == "" {
		return map[string]any{}
	}
	if versions == nil {
		versions = map[string]string{}
	}
	installedSHA := strings.ToLower(strings.TrimSpace(asString(sidecar["sha"])))
	tier := strings.TrimSpace(asString(sidecar["tier"]))
	if tier == "" {
		tier = "community"
	}
	row := map[string]any{
		"catalog_name":  name,
		"catalog_tier":  tier,
		"installed_sha": installedSHA,
	}
	pin, ok := pins[name]
	if !ok || strings.TrimSpace(pin) == "" {
		return row
	}
	row["catalog_sha"] = pin
	if v := strings.TrimSpace(versions[name]); v != "" {
		row["catalog_version"] = v
	} else {
		row["catalog_version"] = nil
	}
	row["update_available"] = installedSHA != "" && !AtCatalogPin(sidecar, pin)
	return row
}
