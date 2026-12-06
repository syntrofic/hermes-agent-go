package plugins

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// CatalogInstallRecordForDir is official catalog_install_record: the
// read_catalog_sidecar shape for an installed plugin dir, or nil.
func CatalogInstallRecordForDir(home, dir string) map[string]any {
	meta := ReadInstallMetadata(home)
	if meta == nil {
		return nil
	}
	root := UserPluginsDir(home)
	parent := filepath.Clean(filepath.Dir(dir))
	if parent != filepath.Clean(root) {
		return nil
	}
	rec, ok := meta[filepath.Base(dir)]
	if !ok || rec == nil {
		return nil
	}
	if block, ok := rec["catalog"].(map[string]any); ok {
		return CatalogInstallRecordFromBlock(block)
	}
	legacyName := strings.TrimSpace(asString(rec["catalog_name"]))
	if legacyName == "" {
		return nil
	}
	tier := strings.TrimSpace(asString(rec["catalog_tier"]))
	if tier == "" {
		tier = "community"
	}
	sha := strings.ToLower(strings.TrimSpace(asString(rec["revision"])))
	return map[string]any{
		"catalog_name": legacyName,
		"repo":         "",
		"sha":          sha,
		"tier":         tier,
		"pin":          "",
	}
}

// LookupCatalogEntry finds a catalog entry by name: HERMES_PLUGIN_CATALOG
// fixture first, then $HERMES_HOME/cache/plugin-catalog.json entries (no
// network). Prefer FindCatalogEntryForUser / LoadCatalogLive when the live
// fetch PR is merged.
func LookupCatalogEntry(home, name string) *CatalogEntry {
	if e := FindCatalogEntry(name); e != nil {
		return e
	}
	return catalogEntryFromLiveCache(home, name)
}

func catalogEntryFromLiveCache(home, name string) *CatalogEntry {
	if strings.TrimSpace(home) == "" || strings.TrimSpace(name) == "" {
		return nil
	}
	path := filepath.Join(filepath.Clean(home), "cache", "plugin-catalog.json")
	st, err := os.Lstat(path)
	if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil || doc == nil {
		return nil
	}
	list, ok := doc["entries"].([]any)
	if !ok {
		return nil
	}
	alias := LegacyPluginAlias(name)
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		e, ok := entryFromMapping(m)
		if !ok {
			continue
		}
		if e.Name == name || (alias != "" && e.Name == alias) {
			cp := e
			return &cp
		}
	}
	return nil
}
