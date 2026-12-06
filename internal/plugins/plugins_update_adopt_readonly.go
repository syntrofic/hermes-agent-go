package plugins

import (
	"fmt"
	"html"
)

// PlanPluginsUpdateFlags admits official _action_update flag combinations.
// Returns error typography when flags conflict; empty means the mutator path
// would run (caller keeps exit 70 / unimplemented).
func PlanPluginsUpdateFlags(name string, yes, force bool) string {
	if name != "" && yes {
		return PluginsUpdateYesWithNameError()
	}
	if name == "" && force {
		return PluginsUpdateForceWithoutNameError()
	}
	return ""
}

// PluginsUpdatePinnedRefuse is update_one's pinned-checkout refuse typography.
// source and revision are TESTONLY fixtures; source is html-escaped like rich.markup.escape.
func PluginsUpdatePinnedRefuse(name, revision, source string) string {
	return fmt.Sprintf(
		"Plugin '%s' is pinned to %s. To move it, run `hermes plugins install %s --force --ref <40-character commit SHA>`.",
		name, revision, html.EscapeString(source))
}

// PluginsUpdateNotGitRefuse is update_one's non-git refuse typography.
func PluginsUpdateNotGitRefuse(name string) string {
	return fmt.Sprintf("Plugin '%s' was not installed from git (no .git directory). Cannot update.", name)
}

// PluginsAdoptNotClassifiableError is cmd_adopt's unclassified refuse.
func PluginsAdoptNotClassifiableError(name string) string {
	return fmt.Sprintf("Error: Plugin '%s' not classifiable.", name)
}

// PluginsAdoptNotSelfClonedError is cmd_adopt's wrong-klass refuse.
func PluginsAdoptNotSelfClonedError(name, klass string) string {
	return fmt.Sprintf("Error: Plugin '%s' is %s, not self-cloned — there is nothing to adopt.", name, klass)
}

// PluginsAdoptNoOriginError is cmd_adopt's missing-origin refuse.
func PluginsAdoptNoOriginError(name string) string {
	return fmt.Sprintf(
		"Error: Plugin '%s' has no readable git origin remote. Add one (git remote add origin <url>) and retry.",
		name)
}

// PluginsAdoptOriginNotInstallableError is cmd_adopt's origin URL refuse.
func PluginsAdoptOriginNotInstallableError(detail string) string {
	return fmt.Sprintf("Error: The dir's origin url is not installable: %s", detail)
}

// PluginsAdoptAlreadyHasProvenanceError is cmd_adopt's duplicate sidecar refuse.
func PluginsAdoptAlreadyHasProvenanceError(name string) string {
	return fmt.Sprintf("Error: Plugin '%s' already has a provenance row.", name)
}

// PluginsAdoptSuccessLine is cmd_adopt's success typography (no write).
// revision may be truncated by caller; empty → "unknown".
func PluginsAdoptSuccessLine(name, source, revision string) string {
	rev := revision
	if rev == "" {
		rev = "unknown"
	} else if len(rev) > 12 {
		rev = rev[:12]
	}
	return fmt.Sprintf(
		"✓ Adopted %s (source: %s, revision: %s). It is now a tracked git install.",
		name, source, rev)
}

// PluginStateQuotaExceededError is PluginState write quota typography (no write).
func PluginStateQuotaExceededError(encodedBytes int) string {
	return fmt.Sprintf(
		"Plugin state quota exceeded: %d bytes is greater than the %d-byte per-plugin quota",
		encodedBytes, PluginStateQuotaBytes)
}

// WouldExceedPluginStateQuota reports whether encodedBytes exceeds the quota.
func WouldExceedPluginStateQuota(encodedBytes int) bool {
	return encodedBytes > PluginStateQuotaBytes
}
