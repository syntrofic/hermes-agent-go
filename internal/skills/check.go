package skills

import (
	"os"
)

// CheckRow is one check_for_skill_updates result row.
type CheckRow struct {
	Name, Identifier, Source, Status string
	CurrentHash, LatestHash          string
}

// CheckForSkillUpdates is official check_for_skill_updates (offline statuses + unavailable
// when no matching source can fetch; network adapters plug in later via SkillFetcher).
func CheckForSkillUpdates(name string, fetch SkillFetcher) []CheckRow {
	installed := NewLockFile().ListInstalled()
	if name != "" {
		var filtered []LockEntry
		for _, e := range installed {
			if e.Name == name {
				filtered = append(filtered, e)
			}
		}
		installed = filtered
	}
	var results []CheckRow
	for _, entry := range installed {
		row := CheckRow{Name: entry.Name, Identifier: entry.Str("identifier"), Source: entry.Str("source")}
		target, err := ResolveLockInstallPath(entry.M.M["install_path"], entry.Name)
		if err != nil {
			results = append(results, CheckRow{Name: row.Name, Identifier: row.Identifier, Source: row.Source, Status: "invalid_install"})
			continue
		}
		st, err := os.Stat(target)
		if err != nil || !st.IsDir() {
			results = append(results, CheckRow{Name: row.Name, Identifier: row.Identifier, Source: row.Source, Status: "orphaned"})
			continue
		}
		if fetch == nil {
			results = append(results, CheckRow{Name: row.Name, Identifier: row.Identifier, Source: row.Source, Status: "unavailable"})
			continue
		}
		latest, ok := fetch(row.Identifier, row.Source)
		if !ok {
			results = append(results, CheckRow{Name: row.Name, Identifier: row.Identifier, Source: row.Source, Status: "unavailable"})
			continue
		}
		cur := entry.Str("content_hash")
		status := "update_available"
		if cur == latest {
			status = "up_to_date"
		}
		results = append(results, CheckRow{
			Name: row.Name, Identifier: row.Identifier, Source: row.Source, Status: status,
			CurrentHash: cur, LatestHash: latest,
		})
	}
	return results
}

// SkillFetcher returns the upstream content hash for identifier from source, ok=false if unavailable.
type SkillFetcher func(identifier, source string) (latestHash string, ok bool)
