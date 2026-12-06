package plugins

import (
	"fmt"
	"sort"
	"strings"
)

// DangerousFindingsSummary is official _dangerous_findings_summary.
// patternIDs are TESTONLY pattern id fixtures — never match bodies.
func DangerousFindingsSummary(criticalCount, totalFindings int, patternIDs []string) string {
	ids := append([]string(nil), patternIDs...)
	sort.Strings(ids)
	names := ""
	if len(ids) > 0 {
		names = " (" + strings.Join(ids, ", ") + ")"
	}
	return fmt.Sprintf("%d critical of %d findings%s", criticalCount, totalFindings, names)
}

// ShouldAllowPluginInstall outcomes as optional tri-state: allow / ask / deny.
const (
	ScanAllowTrue  = "allow"
	ScanAllowAsk   = "ask"
	ScanAllowFalse = "deny"
)

// ShouldAllowPluginInstall is official should_allow_plugin_install over fixtures.
// Returns (kind, reason). criticalPatternIDs used only for dangerous summary (ids only).
func ShouldAllowPluginInstall(verdict string, force bool, findingsCount, criticalCount int, criticalPatternIDs []string) (kind, reason string) {
	switch verdict {
	case "safe":
		return ScanAllowTrue, "Allowed (clean scan)"
	case "caution":
		if force {
			return ScanAllowTrue, fmt.Sprintf("Force-installed despite caution verdict (%d findings)", findingsCount)
		}
		return ScanAllowAsk, fmt.Sprintf("Requires confirmation (caution verdict, %d findings)", findingsCount)
	default: // dangerous and anything else
		return ScanAllowFalse, fmt.Sprintf(
			"Blocked (dangerous verdict, %s). --force does not override a dangerous verdict.",
			DangerousFindingsSummary(criticalCount, findingsCount, criticalPatternIDs))
	}
}

// SecurityScanBlockedHeader is the PluginScanBlocked message lead-in (no report body).
func SecurityScanBlockedHeader(reason string) string {
	return fmt.Sprintf("Security scan blocked plugin install: %s", reason)
}

// SecurityScanBlockedFooter is the trust/config note after the (omitted) report body.
func SecurityScanBlockedFooter() string {
	return "Review the findings above. Install only plugins from sources " +
		"you trust. (Scanning can be configured via plugins.scan_on_install in config.yaml.)"
}

// CautionAcceptedReviewedPinReason is _scan_plugin_tree's reviewed_pin accept reason.
func CautionAcceptedReviewedPinReason() string {
	return "Caution verdict accepted: reviewed catalog pin"
}

// CautionAcceptedByUserReason is _scan_plugin_tree's scan_decision_cb accept reason.
func CautionAcceptedByUserReason() string {
	return "Caution verdict accepted by user"
}

// ScanPluginTree outcomes for PlanScanPluginTreeAdmit.
const (
	ScanTreeDisabled = "disabled"
	ScanTreeAllowed  = "allowed"
	ScanTreeBlocked  = "blocked"
)

// ScanPluginTreePlan is the fixture admit for _scan_plugin_tree (no scan / no disk).
type ScanPluginTreePlan struct {
	Outcome string
	Reason  string
	Header  string // blocked header only; report body intentionally omitted
	Footer  string
}

// PlanScanPluginTreeAdmit mirrors _scan_plugin_tree policy over fixtures.
// Does not scan trees, format reports, or attach finding bodies.
// scanEnabled false → disabled. cbAccepted is only consulted when kind==ask.
func PlanScanPluginTreeAdmit(
	scanEnabled bool,
	verdict string,
	force, reviewedPin, cbPresent, cbAccepted bool,
	findingsCount, criticalCount int,
	criticalPatternIDs []string,
) ScanPluginTreePlan {
	if !scanEnabled {
		return ScanPluginTreePlan{Outcome: ScanTreeDisabled}
	}
	kind, reason := ShouldAllowPluginInstall(verdict, force, findingsCount, criticalCount, criticalPatternIDs)
	if kind == ScanAllowAsk && reviewedPin {
		return ScanPluginTreePlan{Outcome: ScanTreeAllowed, Reason: CautionAcceptedReviewedPinReason()}
	}
	if kind == ScanAllowAsk && cbPresent && cbAccepted {
		return ScanPluginTreePlan{Outcome: ScanTreeAllowed, Reason: CautionAcceptedByUserReason()}
	}
	if kind == ScanAllowTrue {
		return ScanPluginTreePlan{Outcome: ScanTreeAllowed, Reason: reason}
	}
	// ask without accept, or deny
	blockReason := reason
	if kind == ScanAllowAsk {
		blockReason = reason // Requires confirmation...
	}
	return ScanPluginTreePlan{
		Outcome: ScanTreeBlocked,
		Reason:  blockReason,
		Header:  SecurityScanBlockedHeader(blockReason),
		Footer:  SecurityScanBlockedFooter(),
	}
}
