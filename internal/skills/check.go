package skills

import (
	"os"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// CheckRow is one check_for_skill_updates result row.
type CheckRow struct {
	Name, Identifier, Source, Status string
	CurrentHash, LatestHash          string
}

// CheckForSkillUpdates supports a custom bundle hash fetcher.
func CheckForSkillUpdates(name string, fetch SkillFetcher) []CheckRow {
	return defaultHub().checkInstalledSkills(name, func(e LockEntry) (string, bool) {
		if fetch == nil {
			return "", false
		}
		return fetch(e.Str("identifier"), e.Str("source"))
	})
}

// CheckWithSources probes the recorded revision before downloading a complete
// bundle. A missing registry cannot be satisfied from a different adapter.
func CheckWithSources(name string, sources []SkillSource) []CheckRow {
	return defaultHub().CheckWithSources(name, sources)
}
func (h ProfileHub) CheckWithSources(name string, sources []SkillSource) []CheckRow {
	return h.checkInstalledSkills(name, func(e LockEntry) (string, bool) {
		identifier, source := e.Str("identifier"), e.Str("source")
		if source == "skills.sh" {
			source = "skills-sh"
		}
		recorded := ""
		if m, ok := e.M.M["metadata"].(*pyval.Map); ok {
			recorded, _ = m.M["source_revision"].(string)
		}
		var matching []SkillSource
		for _, adapter := range sources {
			if adapter.SourceID() != source {
				continue
			}
			if recorded != "" && adapter.CurrentRevision(identifier) == recorded {
				return e.Str("content_hash"), true
			}
			matching = append(matching, adapter)
		}
		for _, adapter := range matching {
			if b := adapter.Fetch(identifier); b != nil {
				return BundleContentHash(b), true
			}
		}
		return "", false
	})
}

func (h ProfileHub) checkInstalledSkills(name string, fetch func(LockEntry) (string, bool)) []CheckRow {
	installed := h.Lock().ListInstalled()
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
		latest, ok := fetch(entry)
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
