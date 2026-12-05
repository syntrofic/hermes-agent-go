package plugins

import "strings"

// AtCatalogPin is official at_catalog_pin: the install satisfies catalog pin
// entrySHA when sidecar sha or pin (lowercased) equals it. Read-only; no git,
// no writes, no live fetch.
func AtCatalogPin(sidecar map[string]any, entrySHA string) bool {
	entrySHA = strings.ToLower(strings.TrimSpace(entrySHA))
	if entrySHA == "" || sidecar == nil {
		return false
	}
	sha := strings.ToLower(strings.TrimSpace(asString(sidecar["sha"])))
	pin := strings.ToLower(strings.TrimSpace(asString(sidecar["pin"])))
	return entrySHA == sha || entrySHA == pin
}

// CatalogSHAShort is official dashboard sha_short: first 7 hex chars of the pin.
func CatalogSHAShort(entrySHA string) string {
	s := strings.ToLower(strings.TrimSpace(entrySHA))
	if len(s) >= 7 {
		return s[:7]
	}
	return s
}

// CatalogUpdateAvailable is official installed_catalog_state update_available:
// true when an installed sha is present and not at the catalog pin.
func CatalogUpdateAvailable(installedSHA string, sidecar map[string]any, entrySHA string) bool {
	if strings.TrimSpace(installedSHA) == "" {
		return false
	}
	return !AtCatalogPin(sidecar, entrySHA)
}

// CatalogTitles is official catalog_titles over a fixture entry list:
// {catalog_name: title} for entries that carry a non-empty title.
func CatalogTitles(entries []CatalogEntry) map[string]string {
	out := map[string]string{}
	for _, e := range entries {
		if t := strings.TrimSpace(e.Title); t != "" {
			out[e.Name] = t
		}
	}
	return out
}
