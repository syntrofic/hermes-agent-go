package plugins

import (
	"fmt"
	"strings"
)

// Official plugins_cmd_catalog._PLATFORM_ALIASES.
var platformAliases = map[string]string{
	"windows": "win32",
	"macos":   "darwin",
}

// testCatalogOSFamily, when set (tests only), overrides catalogOSFamily.
// Production uses osFamily() (GOOS mapping) — no GPU/registry/WinAPI probe.
var testCatalogOSFamily func() string

func catalogOSFamily() string {
	if testCatalogOSFamily != nil {
		return testCatalogOSFamily()
	}
	return osFamily()
}

// NormalizedPlatforms is official normalized_platforms: catalog labels in
// host OS-family vocabulary (windows→win32, macos→darwin).
func NormalizedPlatforms(platforms []string) map[string]bool {
	out := map[string]bool{}
	for _, p := range platforms {
		key := strings.ToLower(strings.TrimSpace(p))
		if key == "" {
			continue
		}
		if alias, ok := platformAliases[key]; ok {
			key = alias
		}
		out[key] = true
	}
	return out
}

// CatalogPlatformError is the official unsupported-platform sentence from
// _refuse_unsupported_catalog_platform, as a read-only helper (no install refuse).
// Empty platforms mean all OSes. Returns "" when the entry is available here.
func CatalogPlatformError(e CatalogEntry) string {
	if len(e.Platforms) == 0 {
		return ""
	}
	current := catalogOSFamily()
	if NormalizedPlatforms(e.Platforms)[current] {
		return ""
	}
	return fmt.Sprintf("Plugin '%s' is unavailable on %s; supported platforms: %s.",
		e.Name, current, strings.Join(e.Platforms, ", "))
}

// SetTestCatalogOSFamily is tests-only: overrides catalogOSFamily. Pass nil to clear.
func SetTestCatalogOSFamily(fn func() string) { testCatalogOSFamily = fn }
