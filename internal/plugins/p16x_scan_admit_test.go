package plugins

import (
	"strings"
	"testing"
)

func TestDangerousFindingsSummaryAndShouldAllow(t *testing.T) {
	sum := DangerousFindingsSummary(2, 5, []string{"TESTONLY-pat-b", "TESTONLY-pat-a"})
	if sum != "2 critical of 5 findings (TESTONLY-pat-a, TESTONLY-pat-b)" {
		t.Fatalf("%q", sum)
	}
	empty := DangerousFindingsSummary(0, 3, nil)
	if empty != "0 critical of 3 findings" {
		t.Fatalf("%q", empty)
	}
	k, r := ShouldAllowPluginInstall("safe", false, 0, 0, nil)
	if k != ScanAllowTrue || r != "Allowed (clean scan)" {
		t.Fatalf("%s %q", k, r)
	}
	k, r = ShouldAllowPluginInstall("caution", true, 4, 0, nil)
	if k != ScanAllowTrue || !strings.Contains(r, "Force-installed despite caution") || !strings.Contains(r, "4 findings") {
		t.Fatalf("%s %q", k, r)
	}
	k, r = ShouldAllowPluginInstall("caution", false, 4, 0, nil)
	if k != ScanAllowAsk || !strings.Contains(r, "Requires confirmation") {
		t.Fatalf("%s %q", k, r)
	}
	k, r = ShouldAllowPluginInstall("dangerous", true, 3, 1, []string{"TESTONLY-crit"})
	if k != ScanAllowFalse || !strings.Contains(r, "Blocked (dangerous verdict") ||
		!strings.Contains(r, "TESTONLY-crit") || !strings.Contains(r, "--force does not override") {
		t.Fatalf("%s %q", k, r)
	}
}

func TestPlanScanPluginTreeAdmit(t *testing.T) {
	off := PlanScanPluginTreeAdmit(false, "safe", false, false, false, false, 0, 0, nil)
	if off.Outcome != ScanTreeDisabled {
		t.Fatalf("%+v", off)
	}
	clean := PlanScanPluginTreeAdmit(true, "safe", false, false, false, false, 0, 0, nil)
	if clean.Outcome != ScanTreeAllowed || clean.Reason != "Allowed (clean scan)" {
		t.Fatalf("%+v", clean)
	}
	pin := PlanScanPluginTreeAdmit(true, "caution", false, true, false, false, 2, 0, nil)
	if pin.Outcome != ScanTreeAllowed || pin.Reason != CautionAcceptedReviewedPinReason() {
		t.Fatalf("%+v", pin)
	}
	user := PlanScanPluginTreeAdmit(true, "caution", false, false, true, true, 2, 0, nil)
	if user.Outcome != ScanTreeAllowed || user.Reason != CautionAcceptedByUserReason() {
		t.Fatalf("%+v", user)
	}
	blockAsk := PlanScanPluginTreeAdmit(true, "caution", false, false, false, false, 2, 0, nil)
	if blockAsk.Outcome != ScanTreeBlocked ||
		!strings.HasPrefix(blockAsk.Header, "Security scan blocked plugin install:") ||
		blockAsk.Footer != SecurityScanBlockedFooter() ||
		strings.Contains(blockAsk.Header, "match") { // no body
		t.Fatalf("%+v", blockAsk)
	}
	dang := PlanScanPluginTreeAdmit(true, "dangerous", true, false, false, false, 2, 1, []string{"TESTONLY-x"})
	if dang.Outcome != ScanTreeBlocked || !strings.Contains(dang.Reason, "TESTONLY-x") {
		t.Fatalf("%+v", dang)
	}
}
