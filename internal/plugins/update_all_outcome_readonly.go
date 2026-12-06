package plugins

import (
	"fmt"
	"html"
)

// CheckUpdatesTableTitle is official cmd_check_updates Table title.
const CheckUpdatesTableTitle = "Plugin updates"

// UpdateAllPlanTableTitle is official _print_plan table title.
const UpdateAllPlanTableTitle = "Plugin updates available"

// UpdateAllSummaryHeader is cmd_update_all's summary section header (plain).
func UpdateAllSummaryHeader() string {
	return "Summary"
}

// FormatUpdateMovedDetail is _update_one's success detail: current[:8]..latest[:8].
func FormatUpdateMovedDetail(current, latest string) string {
	return shortSHA8(current) + ".." + shortSHA8(latest)
}

// UpdateOfNotAppliedLine is the console refuse when RepinConsentRequired is raised.
// name is escaped like rich.markup.escape; detail is the exception text (already plain).
func UpdateOfNotAppliedLine(name, detail string) string {
	return fmt.Sprintf("Update of %s not applied: %s", html.EscapeString(name), html.EscapeString(detail))
}

// UpdateNotAppliedDetail is the failed-status detail after _short("not applied: …").
func UpdateNotAppliedDetail(excText string) string {
	return ShortUpdateFailureDetail("not applied: " + excText)
}

// UpdateNoLongerInstalledDetail is _update_one when the plugin dir vanished.
func UpdateNoLongerInstalledDetail() string {
	return "no longer installed"
}

// UpdateBlockedLine is cmd_update's PluginScanBlocked refuse (plain, no Rich).
func UpdateBlockedLine(detail string) string {
	return "Blocked: " + detail
}

// UpdateErrorLine is cmd_update / _update_one PluginOperationError refuse (plain).
func UpdateErrorLine(detail string) string {
	return "Error: " + detail
}

// UpdateExceptionErrorLine is the unexpected Exception print in _update_one.
func UpdateExceptionErrorLine(typeName, message string) string {
	return fmt.Sprintf("Error: %s: %s", typeName, message)
}

// UpdateExceptionFailureDetail is _short(f"{type}: {exc}") for batch failed detail.
func UpdateExceptionFailureDetail(typeName, message string) string {
	return ShortUpdateFailureDetail(typeName + ": " + message)
}

// UpdateOneOutcomeKind classifies fixture outcomes for PlanUpdateOneOutcome.
type UpdateOneOutcomeKind string

const (
	UpdateOneMoved            UpdateOneOutcomeKind = "moved"
	UpdateOneUnchanged        UpdateOneOutcomeKind = "unchanged"
	UpdateOneMissing          UpdateOneOutcomeKind = "missing"
	UpdateOneConsentRequired  UpdateOneOutcomeKind = "consent_required"
	UpdateOneOpError          UpdateOneOutcomeKind = "op_error"
	UpdateOneScanBlocked      UpdateOneOutcomeKind = "scan_blocked"
	UpdateOneException        UpdateOneOutcomeKind = "exception"
)

// UpdateOneOutcome is the (status, detail, consoleLine) shape without applying.
type UpdateOneOutcome struct {
	Status      string // updated / current / failed
	Detail      string
	ConsoleLine string // optional refuse/progress line (plain)
}

// PlanUpdateOneOutcome mirrors _update_one / cmd_update refuse mapping over fixtures.
// Does not call update_one, clone, pull, or write. For consent_required, excText is
// the RepinConsentRequired message; for exception, typeName+excText are used.
func PlanUpdateOneOutcome(kind UpdateOneOutcomeKind, name, current, latest, excText, typeName string) UpdateOneOutcome {
	switch kind {
	case UpdateOneMissing:
		return UpdateOneOutcome{
			Status: "failed",
			Detail: UpdateNoLongerInstalledDetail(),
		}
	case UpdateOneConsentRequired:
		return UpdateOneOutcome{
			Status:      "failed",
			Detail:      UpdateNotAppliedDetail(excText),
			ConsoleLine: UpdateOfNotAppliedLine(name, excText),
		}
	case UpdateOneOpError:
		return UpdateOneOutcome{
			Status:      "failed",
			Detail:      ShortUpdateFailureDetail(excText),
			ConsoleLine: UpdateErrorLine(excText),
		}
	case UpdateOneScanBlocked:
		return UpdateOneOutcome{
			Status:      "failed",
			Detail:      ShortUpdateFailureDetail(excText),
			ConsoleLine: UpdateBlockedLine(excText),
		}
	case UpdateOneException:
		if typeName == "" {
			typeName = "Exception"
		}
		return UpdateOneOutcome{
			Status:      "failed",
			Detail:      UpdateExceptionFailureDetail(typeName, excText),
			ConsoleLine: UpdateExceptionErrorLine(typeName, excText),
		}
	case UpdateOneUnchanged:
		return UpdateOneOutcome{Status: "current", Detail: ""}
	case UpdateOneMoved:
		return UpdateOneOutcome{
			Status: "updated",
			Detail: FormatUpdateMovedDetail(current, latest),
		}
	default:
		return UpdateOneOutcome{
			Status: "failed",
			Detail: PlanUpdateAllSkipUnknown(""),
		}
	}
}

// FormatUpdateAllOutcomesSummary renders cmd_update_all's Summary block (plain).
func FormatUpdateAllOutcomesSummary(outcomes []UpdateOneOutcome, names []string) []string {
	lines := []string{UpdateAllSummaryHeader()}
	for i, o := range outcomes {
		name := ""
		if i < len(names) {
			name = names[i]
		}
		lines = append(lines, FormatUpdateAllSummaryLine(o.Status, name, o.Detail))
	}
	return lines
}

// UpdateAllAnyFailed reports whether any outcome status is failed (exit-1 gate).
func UpdateAllAnyFailed(outcomes []UpdateOneOutcome) bool {
	for _, o := range outcomes {
		if o.Status == "failed" {
			return true
		}
	}
	return false
}

// PluginsSlashUpdateHeader is the "/plugins update" result prefix (no apply).
func PluginsSlashUpdateHeader() string {
	return "Plugin updates:"
}

// NormalizeCheckUpdatesTable ensures empty tables still carry the official title+footer.
func FormatCheckUpdatesEmptyTable() string {
	return FormatCheckUpdateTable(nil)
}

