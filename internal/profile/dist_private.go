package profile

import (
	"fmt"
	"path/filepath"
	"strings"
)

func foldParts(parts []string) []string {
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = strings.ToLower(p)
	}
	return out
}

func hasPartsPrefix(parts, prefix []string) bool {
	if len(prefix) > len(parts) {
		return false
	}
	for i := range prefix {
		if parts[i] != prefix[i] {
			return false
		}
	}
	return true
}

// pathIsPrivate is profiles.profile_path_is_private.
func pathIsPrivate(parts []string) bool {
	f := foldParts(parts)
	if len(f) == 1 && storeCopyRe != nil && storeCopyRe.MatchString(f[0]) {
		return true
	}
	for _, s := range tables.CredentialPaths {
		pref := strings.Split(strings.ToLower(s), "/")
		if hasPartsPrefix(f, pref) {
			return true
		}
	}
	return false
}

// pathContainsPrivateStore is profiles.profile_path_contains_private_store.
func pathContainsPrivateStore(parts []string) bool {
	f := foldParts(parts)
	for _, s := range tables.CredentialPaths {
		store := strings.Split(strings.ToLower(s), "/")
		if len(store) <= len(f) {
			continue
		}
		if hasPartsPrefix(store, f) {
			return true
		}
	}
	return false
}

func normalizeArchiveParts(member string) ([]string, error) {
	n := strings.ReplaceAll(member, "\\", "/")
	var parts []string
	for _, p := range strings.Split(n, "/") {
		if p != "" && p != "." {
			parts = append(parts, p)
		}
	}
	drive := len(member) >= 2 && member[1] == ':'
	if n == "" || strings.HasPrefix(n, "/") || drive || len(parts) == 0 {
		return nil, fmt.Errorf("Unsafe archive member path: %s", member)
	}
	for _, p := range parts {
		if p == ".." {
			return nil, fmt.Errorf("Unsafe archive member path: %s", member)
		}
	}
	return parts, nil
}

var cronStoreRel = []string{"cron", "jobs.json"}

func isInstallerOwnedPath(parts []string) bool {
	if pathIsPrivate(parts) {
		return true
	}
	if len(parts) < 2 {
		return false
	}
	if parts[0] == "cron" {
		return !(len(parts) >= 2 && parts[0] == cronStoreRel[0] && parts[1] == cronStoreRel[1] && len(parts) == 2)
	}
	return parts[0] == "skills" && len(parts) == 2 && strings.HasPrefix(parts[1], ".")
}

func userOwnedExclude() map[string]bool {
	out := map[string]bool{}
	for _, s := range tables.DefaultExportExcludeRoot {
		out[s] = true
	}
	for _, s := range []string{"memories", "sessions", "plans", "workspace", "home", "backups", "cache", "local"} {
		out[s] = true
	}
	return out
}

func partsEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func joinParts(parts []string) string { return filepath.Join(parts...) }
