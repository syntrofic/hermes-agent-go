package tuigateway

import (
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

// Official methods_plugin_catalog.py plugins.catalog.lookup: bare catalog name
// → found / unknown / invalid_name / unavailable. Uses the in-tree (or
// HERMES_PLUGIN_CATALOG) catalog; live fetch is a later shared concern — when
// the catalog dir is empty the answer is unavailable, matching official's
// "nothing readable at all".

func init() {
	Register("plugins.catalog.lookup", func(c Conn, rid any, params map[string]any) any {
		name := strings.TrimSpace(strOrEmpty(params["name"]))
		if !plugins.LooksLikeCatalogName(name) {
			return OK(rid, map[string]any{"status": "invalid_name"})
		}
		entries := plugins.LoadCatalog()
		if len(entries) == 0 {
			return OK(rid, map[string]any{"status": "unavailable"})
		}
		var entry *plugins.CatalogEntry
		for i := range entries {
			if entries[i].Name == name {
				entry = &entries[i]
				break
			}
		}
		removed := plugins.LoadRemovedEntries(home.Dir())
		if entry == nil || plugins.MatchRemoved(entry.Name, removed) != nil || plugins.MatchRemoved(entry.Repo, removed) != nil {
			return OK(rid, map[string]any{"status": "unknown"})
		}
		return OK(rid, map[string]any{
			"status": "found",
			"entry": map[string]any{
				"name":   entry.Name,
				"repo":   entry.Repo,
				"sha":    entry.SHA,
				"subdir": entry.Subdir,
				"tier":   entry.Tier,
			},
		})
	})
}

func strOrEmpty(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
