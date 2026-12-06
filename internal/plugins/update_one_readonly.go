package plugins

import (
	"fmt"
	"sort"
	"strings"
)

// shortSHA8Prefix truncates a revision for re-install/update detail (official [:8]).
func shortSHA8Prefix(sha string) string {
	sha = strings.TrimSpace(sha)
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}

// UpdateProgressLine is _update_one_locked's before_pull progress (plain).
func UpdateProgressLine(name string) string {
	return fmt.Sprintf("Updating %s...", name)
}

// PluginAlreadyUpToDateLine is _update_one_locked's unchanged success (plain).
func PluginAlreadyUpToDateLine(name string) string {
	return fmt.Sprintf("✓ Plugin %s is already up to date.", name)
}

// PluginUpdatedLine is _update_one_locked's moved success (plain).
func PluginUpdatedLine(name string) string {
	return fmt.Sprintf("✓ Plugin %s updated.", name)
}

// NewCapabilitiesReviewHint is the non-interactive update re-consent pointer (plain).
func NewCapabilitiesReviewHint(pluginID string) string {
	return fmt.Sprintf(
		"Plugin %s has new capabilities; review them with `hermes plugins capabilities %s`.",
		pluginID, pluginID)
}

// ReInstalledFromLine is _reclone_plugin_update's moved output (no re-clone).
// source must be a TESTONLY fixture URL/identifier — never a live remote.
func ReInstalledFromLine(source, previous, revision string) string {
	return fmt.Sprintf("Re-installed from %s: %s..%s",
		source, shortSHA8Prefix(previous), shortSHA8Prefix(revision))
}

// RecloneUpdateAlreadyUpToDate is _reclone_plugin_update when revision == previous.
func RecloneUpdateAlreadyUpToDate() string {
	return "Already up to date."
}

// PlanRecloneUpdateOutput mirrors _reclone_plugin_update's return string over fixtures.
// Does not clone, pull, or write.
func PlanRecloneUpdateOutput(source, previous, revision string) string {
	if revision != "" && revision == previous {
		return RecloneUpdateAlreadyUpToDate()
	}
	prev := previous
	if prev == "" {
		prev = ""
	}
	return ReInstalledFromLine(source, prev, revision)
}

// PlanUpdateOneConsoleOutcome mirrors _update_one_locked's final console outcome over pull output.
// Does not pull, scan, or write. Returns (moved, successLine).
func PlanUpdateOneConsoleOutcome(name, pullOutput string) (moved bool, line string) {
	out := strings.TrimSpace(pullOutput)
	if strings.Contains(out, "Already up to date") {
		return false, PluginAlreadyUpToDateLine(name)
	}
	return true, PluginUpdatedLine(name)
}

// InspectLocalChangesGitUnavailable is _local_changes when git is missing (no git invoke).
func InspectLocalChangesGitUnavailable(pluginDirName string) string {
	return fmt.Sprintf(
		"Could not inspect local changes for '%s': git executable is unavailable.",
		pluginDirName)
}

// InspectLocalChangesFailed is _local_changes when git status fails.
// detail must be a TESTONLY fixture — never echo real git stderr.
func InspectLocalChangesFailed(pluginDirName, detail string) string {
	if detail == "" {
		detail = "git status failed"
	}
	return fmt.Sprintf("Could not inspect local changes for '%s': %s", pluginDirName, detail)
}

// CouldNotPreserveUserFilesError is _carry_user_files walk onerror typography.
// oldDisplay must be a TESTONLY path fixture — never echo real paths.
func CouldNotPreserveUserFilesError(oldDisplay, excText string) string {
	return fmt.Sprintf("Could not preserve user files from '%s': %s", oldDisplay, excText)
}

// CannotPreserveUserFileError is _carry_user_files conflict refuse.
// rel must be a TESTONLY relative path fixture.
func CannotPreserveUserFileError(rel, reason string) string {
	if reason == "" {
		reason = "its destination conflicts with the updated plugin"
	}
	return fmt.Sprintf(
		"Cannot preserve user file '%s': %s. The installed plugin was left unchanged.",
		rel, reason)
}

// CannotPreserveSymlinkedUserFilesError is _carry_user_files linked refuse.
// rels must be TESTONLY relative path fixtures (sorted for stable typography).
func CannotPreserveSymlinkedUserFilesError(rels []string) string {
	sorted := append([]string{}, rels...)
	sort.Strings(sorted)
	return fmt.Sprintf(
		"Cannot preserve symlinked user file(s) %s: links are not followed "+
			"into an update. Replace each with a regular file (or remove it) and retry. "+
			"The installed plugin was left unchanged.",
		strings.Join(sorted, ", "))
}

// LocalEditsNotCarriedWarning is repin_catalog_plugin's modified-tracked warning.
// backupDisplay must be a TESTONLY path fixture — never echo real backup paths.
func LocalEditsNotCarriedWarning(modifiedCount int, backupDisplay string) string {
	return fmt.Sprintf(
		"Local edits to %d tracked file(s) were not carried over; copies are under %s "+
			"(the previous version's files, re-apply by hand).",
		modifiedCount, backupDisplay)
}

// PluginRenamedItselfWarning is repin_catalog_plugin's rename warning (no remove/write).
func PluginRenamedItselfWarning(oldName, installedName string) string {
	return fmt.Sprintf(
		"Plugin renamed itself from '%s' to '%s'; the old directory was removed.",
		oldName, installedName)
}

// CatalogUpdateAmbiguousRecordError is repin post-publish ambiguous install record refuse.
func CatalogUpdateAmbiguousRecordError(matchesDisplay string) string {
	if matchesDisplay == "" {
		matchesDisplay = "missing"
	}
	return fmt.Sprintf(
		"Catalog update published but its install record is ambiguous: %s.",
		matchesDisplay)
}
