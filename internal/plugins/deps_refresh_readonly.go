package plugins

import (
	"fmt"
	"strings"
)

// NodeDependenciesCouldNotBeRefreshedError is _refresh_declared_dependencies' node sidecar refuse.
// reason must be a TESTONLY fixture — never echo real npm paths.
func NodeDependenciesCouldNotBeRefreshedError(reason string) string {
	return fmt.Sprintf(
		"Node dependencies could not be refreshed: %s. "+
			"The installed plugin and active environment are unchanged.",
		reason)
}

// UpdateDeclaresNewPythonDepsRefuse is the unattended (non-interactive) new-deps refuse.
// addedSpecs are TESTONLY requirement fixtures; empty → "in its pyproject.toml".
func UpdateDeclaresNewPythonDepsRefuse(pluginDirName string, addedSpecs []string) string {
	what := "in its pyproject.toml"
	if len(addedSpecs) > 0 {
		what = strings.Join(addedSpecs, ", ")
	}
	return fmt.Sprintf(
		"The update declares new Python dependencies (%s); "+
			"run `hermes plugins update %s` in a terminal to review them.",
		what, pluginDirName)
}

// UpdateDeclinedError is interactive consent decline after _consent_python_deps.
// reasonText must be a TESTONLY ConsentRefusal.Text fixture — never echo secrets.
func UpdateDeclinedError(reasonText string) string {
	return fmt.Sprintf(
		"Update declined: %s. The installed plugin and active environment are unchanged.",
		reasonText)
}

// RefreshDeclaredDeps outcomes for PlanRefreshDeclaredDependencies.
const (
	RefreshDepsOK            = "ok"
	RefreshDepsNodeFailed    = "node_failed"
	RefreshDepsDisabledSkip  = "disabled_skip"
	RefreshDepsNoNeed        = "no_need"
	RefreshDepsUnattended    = "unattended_refuse"
	RefreshDepsDeclined      = "declined"
	RefreshDepsWouldConsent  = "would_consent" // interactive + consented (no install)
)

// RefreshDeclaredDepsPlan is the fixture plan for _refresh_declared_dependencies (no install).
type RefreshDeclaredDepsPlan struct {
	Outcome string
	Message string
}

// PlanRefreshDeclaredDependencies mirrors _refresh_declared_dependencies gates over fixtures.
// Does not install node/python deps, call PM, prompt TTY, or write.
// nodeRefreshNeeded / nodeReason stand in for package.json drift + install_node_sidecar.
// enabledInWorkspace stands in for enabled_plugin_dirs membership.
// afterNeeds / beforeNeeds / addedSpecs stand in for declaration comparison.
// interactive / consented stand in for TTY consent.
func PlanRefreshDeclaredDependencies(
	nodeRefreshNeeded bool,
	nodeReason string,
	enabledInWorkspace bool,
	afterNeeds, beforeNeeds bool,
	addedSpecs []string,
	interactive, consented bool,
	pluginDirName string,
) RefreshDeclaredDepsPlan {
	if nodeRefreshNeeded && nodeReason != "" {
		return RefreshDeclaredDepsPlan{
			Outcome: RefreshDepsNodeFailed,
			Message: NodeDependenciesCouldNotBeRefreshedError(nodeReason),
		}
	}
	if !enabledInWorkspace {
		return RefreshDeclaredDepsPlan{Outcome: RefreshDepsDisabledSkip}
	}
	if !afterNeeds {
		return RefreshDeclaredDepsPlan{Outcome: RefreshDepsNoNeed}
	}
	if len(addedSpecs) == 0 && beforeNeeds {
		return RefreshDeclaredDepsPlan{Outcome: RefreshDepsNoNeed}
	}
	if !interactive {
		return RefreshDeclaredDepsPlan{
			Outcome: RefreshDepsUnattended,
			Message: UpdateDeclaresNewPythonDepsRefuse(pluginDirName, addedSpecs),
		}
	}
	if !consented {
		reason := ConsentRefusalDeclined().Text
		return RefreshDeclaredDepsPlan{
			Outcome: RefreshDepsDeclined,
			Message: UpdateDeclinedError(reason),
		}
	}
	return RefreshDeclaredDepsPlan{Outcome: RefreshDepsWouldConsent}
}

// AutostashCouldNotStashError is _autostash_dirty_tree when stash did not advance.
// scrubbedDetail must be a TESTONLY fixture (already scrubbed) — never pass raw git stderr.
func AutostashCouldNotStashError(scrubbedDetail string) string {
	msg := "Local changes in the plugin checkout could not be " +
		"stashed; update aborted before touching the checkout."
	if scrubbedDetail != "" {
		msg += "\n" + scrubbedDetail
	}
	return msg
}

// CouldNotDetermineInstalledGitRevisionPrefix is _git_head_revision's failure_prefix.
func CouldNotDetermineInstalledGitRevisionPrefix() string {
	return "Could not determine installed Git revision:\n"
}

// CouldNotDetermineInstalledGitRevisionError joins the prefix with a scrubbed TESTONLY detail.
func CouldNotDetermineInstalledGitRevisionError(scrubbedDetail string) string {
	return CouldNotDetermineInstalledGitRevisionPrefix() + scrubbedDetail
}

// InstallDeclinedError is publish_plugin's fresh-install consent refuse.
func InstallDeclinedError(reasonText string) string {
	return fmt.Sprintf("Install declined: %s. Nothing was installed.", reasonText)
}

// ReinstallDeclinedError is publish_plugin's replacement consent refuse.
func ReinstallDeclinedError(reasonText string) string {
	return fmt.Sprintf(
		"Reinstall declined: %s. The installed plugin and active environment are unchanged.",
		reasonText)
}

// PlanPublishConsentRefuse mirrors publish_plugin's require_consent gate over fixtures.
// Does not sync_venv, write, or install. targetExists chooses Install vs Reinstall copy.
// Returns "" when admitted (assumeConsent / !requireConsent / not enabled).
func PlanPublishConsentRefuse(
	requireConsent, assumeConsent, enabledInWorkspace, targetExists bool,
	reasonText string,
) string {
	if !requireConsent || assumeConsent {
		return ""
	}
	if !enabledInWorkspace {
		return ""
	}
	// consented=false path — reasonText is TESTONLY ConsentRefusal text
	if targetExists {
		return ReinstallDeclinedError(reasonText)
	}
	return InstallDeclinedError(reasonText)
}
