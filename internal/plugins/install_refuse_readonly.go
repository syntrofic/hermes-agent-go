package plugins

import (
	"fmt"
	"strings"
)

// shortSHA12 truncates a commit id for refuse typography (official [:12]).
func shortSHA12(sha string) string {
	sha = strings.TrimSpace(sha)
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

// KnownIssueWarnings is official _known_issue_warnings: informational only (never a gate).
// Issues must be TESTONLY fixtures — never echo live catalog copy in reports.
func KnownIssueWarnings(issues []string) []string {
	if len(issues) == 0 {
		return nil
	}
	out := make([]string, 0, len(issues))
	for _, issue := range issues {
		out = append(out, "Known issue: "+issue)
	}
	return out
}

// InspectedPinMismatchError is _clone_at_reviewed_commit's pin≠reviewed refuse
// (failure_class already_installed). No clone.
func InspectedPinMismatchError(requestedRevision, inspectedSHA string) string {
	return fmt.Sprintf(
		"This plugin is pinned to commit %s, not the commit %s you reviewed. "+
			"Reinstall it with that pin, or re-open the install dialog.",
		shortSHA12(requestedRevision), shortSHA12(inspectedSHA))
}

// PluginSourceMovedError is PluginSourceMoved typography when HEAD ≠ reviewed sha.
// failure_class clone_failed; clients see source_moved on the manage envelope.
func PluginSourceMovedError(headSHA, inspectedSHA string) string {
	return fmt.Sprintf(
		"The source changed since you reviewed it: it is now at commit %s, not %s. "+
			"Re-open the install dialog to review the new version.",
		shortSHA12(headSHA), shortSHA12(inspectedSHA))
}

// InspectedCloneAdmit outcomes for PlanInspectedCloneAdmit.
const (
	InspectedCloneOK           = "ok"
	InspectedClonePinMismatch  = "pin_mismatch"
	InspectedCloneSourceMoved  = "source_moved"
	InspectedClonePassthrough  = "passthrough" // no inspected_sha → ordinary clone path (not run here)
)

// InspectedClonePlan is the fixture plan for _clone_at_reviewed_commit gates (no clone).
type InspectedClonePlan struct {
	Outcome string
	Message string // refuse text when not OK/passthrough
}

// PlanInspectedCloneAdmit mirrors _clone_at_reviewed_commit refusal gates over fixtures.
// Does not clone, resolve git, or write. catalogPin skips the pin≠reviewed check
// (official: only when not catalog_pin and requested_revision is set).
// headSHA / inspectedSHA / requestedRevision are TESTONLY commit fixtures.
func PlanInspectedCloneAdmit(
	inspectedSHA, requestedRevision, headSHA string,
	catalogPin bool,
) InspectedClonePlan {
	if inspectedSHA == "" {
		return InspectedClonePlan{Outcome: InspectedClonePassthrough}
	}
	sha := strings.TrimSpace(inspectedSHA)
	if !catalogPin && requestedRevision != "" && requestedRevision != sha {
		return InspectedClonePlan{
			Outcome: InspectedClonePinMismatch,
			Message: InspectedPinMismatchError(requestedRevision, sha),
		}
	}
	if headSHA != sha {
		return InspectedClonePlan{
			Outcome: InspectedCloneSourceMoved,
			Message: PluginSourceMovedError(headSHA, sha),
		}
	}
	return InspectedClonePlan{Outcome: InspectedCloneOK}
}

// InstallOperationErrorResult is the manage/install exception envelope over fixtures.
// sourceMoved marks PluginSourceMoved (official: {"ok": False, "error", "source_moved": True}).
func InstallOperationErrorResult(errorText string, sourceMoved bool) map[string]any {
	out := map[string]any{
		"ok":    false,
		"error": errorText,
	}
	if sourceMoved {
		out["source_moved"] = true
	}
	return out
}

// OutsideCatalogLinkError is install-core's symlink/junction slot refuse
// (failure_class already_installed). Paths must be TESTONLY fixtures — never echo realpaths.
func OutsideCatalogLinkError(pluginName, linkDisplay, realPathDisplay string) string {
	return fmt.Sprintf(
		"Plugin '%s' is already installed outside the catalog: %s is a link to %s. "+
			"Delete that link to install the catalog version.",
		pluginName, linkDisplay, realPathDisplay)
}

// ForeignCheckoutError is _foreign_checkout_error typography over fixtures (no git).
// targetDisplay / resolvedDisplay must be TESTONLY path fixtures — never echo real paths.
// empty resolvedDisplay stands in for "no repository".
func ForeignCheckoutError(targetDisplay, resolvedDisplay string) string {
	resolved := resolvedDisplay
	if resolved == "" {
		resolved = "no repository"
	}
	return fmt.Sprintf(
		"%s is not its own git checkout (git resolves it to %s); reinstall the plugin from its source.",
		targetDisplay, resolved)
}

// ScanDecisionBanner is interactive_scan_decision's caution header (plain; no report body).
// Do not include format_scan_report text here — threat findings stay pattern_id-only elsewhere.
func ScanDecisionBanner() string {
	return "⚠ Security scan flagged this plugin:"
}

// ScanAnywayPrompt is the shared install/update caution [y/N] prompt (no TTY input).
// verb is typically "Install" or "Update".
func ScanAnywayPrompt(verb string) string {
	if verb == "" {
		verb = "Install"
	}
	return fmt.Sprintf("  %s anyway? Only continue if you trust the source. [y/N]: ", verb)
}

// PlanScanDecision mirrors interactive_scan_decision's admit outcome over fixtures.
// Does not print a scan report, prompt TTY, or install. isTTY + accepted stand in for the answer.
func PlanScanDecision(isTTY, accepted bool) bool {
	return isTTY && accepted
}

// CatalogMissingInstallError is _resolve_source's catalog_name miss envelope error text.
func CatalogMissingInstallError(catalogName string) string {
	return fmt.Sprintf("'%s' is not in the Hermes plugin catalog.", catalogName)
}
