package plugins

import (
	"strings"
	"testing"
)

func TestUpdateAllTitlesAndMovedDetail(t *testing.T) {
	if CheckUpdatesTableTitle != "Plugin updates" {
		t.Fatal("check title")
	}
	if UpdateAllPlanTableTitle != "Plugin updates available" {
		t.Fatal("plan title")
	}
	if UpdateAllSummaryHeader() != "Summary" {
		t.Fatal("summary")
	}
	if PluginsSlashUpdateHeader() != "Plugin updates:" {
		t.Fatal("slash header")
	}
	empty := FormatCheckUpdatesEmptyTable()
	if !strings.HasPrefix(empty, "Plugin updates\n") {
		t.Fatalf("empty table: %q", empty)
	}
	if !strings.Contains(empty, CheckUpdatesFooter()) {
		t.Fatal("footer")
	}
	got := FormatUpdateMovedDetail("0123456789abcdef", "fedcba9876543210")
	if got != "01234567..fedcba98" {
		t.Fatalf("moved: %q", got)
	}
	if FormatUpdateMovedDetail("", "") != ".." {
		t.Fatal("empty shas")
	}
}

func TestUpdateNotAppliedAndErrorTypography(t *testing.T) {
	line := UpdateOfNotAppliedLine("TESTONLY-p", "adds tools: TESTONLY-t. Confirm to continue.")
	if !strings.HasPrefix(line, "Update of TESTONLY-p not applied: ") {
		t.Fatalf("line: %q", line)
	}
	esc := UpdateOfNotAppliedLine("a<b>", "x&y")
	if !strings.Contains(esc, "a&lt;b&gt;") || !strings.Contains(esc, "x&amp;y") {
		t.Fatalf("escape: %q", esc)
	}
	detail := UpdateNotAppliedDetail("adds tools: x")
	if !strings.HasPrefix(detail, "not applied: ") {
		t.Fatalf("detail: %q", detail)
	}
	if UpdateNoLongerInstalledDetail() != "no longer installed" {
		t.Fatal("missing")
	}
	if UpdateBlockedLine("TESTONLY-scan") != "Blocked: TESTONLY-scan" {
		t.Fatal("blocked")
	}
	if UpdateErrorLine("TESTONLY-op") != "Error: TESTONLY-op" {
		t.Fatal("error")
	}
	if UpdateExceptionErrorLine("TimeoutError", "boom") != "Error: TimeoutError: boom" {
		t.Fatal("exc line")
	}
	if UpdateExceptionFailureDetail("TimeoutError", "boom") != "TimeoutError: boom" {
		t.Fatal("exc detail")
	}
}

func TestPlanUpdateOneOutcome(t *testing.T) {
	moved := PlanUpdateOneOutcome(UpdateOneMoved, "TESTONLY-a", "aaaaaaaa", "bbbbbbbb", "", "")
	if moved.Status != "updated" || moved.Detail != "aaaaaaaa..bbbbbbbb" {
		t.Fatalf("moved: %+v", moved)
	}
	cur := PlanUpdateOneOutcome(UpdateOneUnchanged, "TESTONLY-a", "", "", "", "")
	if cur.Status != "current" || cur.Detail != "" {
		t.Fatalf("current: %+v", cur)
	}
	miss := PlanUpdateOneOutcome(UpdateOneMissing, "TESTONLY-a", "", "", "", "")
	if miss.Status != "failed" || miss.Detail != "no longer installed" {
		t.Fatalf("missing: %+v", miss)
	}
	consent := PlanUpdateOneOutcome(UpdateOneConsentRequired, "TESTONLY-a", "", "", "Confirm to continue.", "")
	if consent.Status != "failed" || !strings.HasPrefix(consent.Detail, "not applied: ") {
		t.Fatalf("consent: %+v", consent)
	}
	if !strings.Contains(consent.ConsoleLine, "not applied:") {
		t.Fatalf("consent console: %q", consent.ConsoleLine)
	}
	op := PlanUpdateOneOutcome(UpdateOneOpError, "TESTONLY-a", "", "", "TESTONLY-gone", "")
	if op.Status != "failed" || op.Detail != "TESTONLY-gone" || op.ConsoleLine != "Error: TESTONLY-gone" {
		t.Fatalf("op: %+v", op)
	}
	scan := PlanUpdateOneOutcome(UpdateOneScanBlocked, "TESTONLY-a", "", "", "TESTONLY-threat", "")
	if scan.ConsoleLine != "Blocked: TESTONLY-threat" {
		t.Fatalf("scan: %+v", scan)
	}
	exc := PlanUpdateOneOutcome(UpdateOneException, "TESTONLY-a", "", "", "timeout", "TimeoutError")
	if exc.Detail != "TimeoutError: timeout" || !strings.Contains(exc.ConsoleLine, "TimeoutError: timeout") {
		t.Fatalf("exc: %+v", exc)
	}
}

func TestFormatUpdateAllOutcomesSummaryAndAnyFailed(t *testing.T) {
	outcomes := []UpdateOneOutcome{
		PlanUpdateOneOutcome(UpdateOneMoved, "TESTONLY-a", "11111111", "22222222", "", ""),
		PlanUpdateOneOutcome(UpdateOneConsentRequired, "TESTONLY-b", "", "", "widen", ""),
		PlanUpdateOneOutcome(UpdateOneUnchanged, "TESTONLY-c", "", "", "", ""),
	}
	names := []string{"TESTONLY-a", "TESTONLY-b", "TESTONLY-c"}
	lines := FormatUpdateAllOutcomesSummary(outcomes, names)
	if lines[0] != "Summary" {
		t.Fatalf("header: %v", lines)
	}
	if !strings.Contains(lines[1], "✓ updated") || !strings.Contains(lines[1], "11111111..22222222") {
		t.Fatalf("updated line: %q", lines[1])
	}
	if !strings.Contains(lines[2], "✗ failed") || !strings.Contains(lines[2], "not applied:") {
		t.Fatalf("failed line: %q", lines[2])
	}
	if !strings.Contains(lines[3], "= already current") {
		t.Fatalf("current line: %q", lines[3])
	}
	if !UpdateAllAnyFailed(outcomes) {
		t.Fatal("any failed")
	}
	if UpdateAllAnyFailed([]UpdateOneOutcome{outcomes[0], outcomes[2]}) {
		t.Fatal("none failed")
	}
}

func TestPlatformActionsAuditEdges(t *testing.T) {
	long := strings.Repeat("x", 600)
	failed := PlatformActionsActionFailedErr(long)
	if failed["error"] != "action_failed" {
		t.Fatalf("code: %#v", failed)
	}
	detail, _ := failed["detail"].(string)
	if len(detail) != 512 {
		t.Fatalf("clip len=%d", len(detail))
	}
	prof := PlatformActionsProfileUnresolvedErr("telegram")
	if !strings.Contains(prof["detail"].(string), "active profile could not be resolved") {
		t.Fatalf("profile: %#v", prof)
	}
	routed := PlatformActionsNotRoutedErr("discord", "TESTONLY-chat", "TESTONLY-prof")
	if routed["detail"] != "discord:TESTONLY-chat is not routed to profile TESTONLY-prof" {
		t.Fatalf("routed: %#v", routed)
	}
	if PlatformActionsDiscordClientUnavailableErr()["detail"] != "discord client unavailable" {
		t.Fatal("discord client")
	}
	if PlatformActionsDiscordIDsMustBeNumericErr()["detail"] != "discord ids must be numeric" {
		t.Fatal("discord ids")
	}
	ok := PlatformActionOK(map[string]any{"action": "add_reaction"})
	auditOK := PlatformActionAuditFromResult("TESTONLY-p", "add_reaction", "telegram", ok)
	if auditOK != "platform_action plugin=TESTONLY-p verb=add_reaction platform=telegram ok=true" {
		t.Fatalf("audit ok: %q", auditOK)
	}
	auditErr := PlatformActionAuditFromResult("TESTONLY-p", "add_reaction", "telegram", failed)
	if !strings.HasSuffix(auditErr, "ok=false error=action_failed") {
		t.Fatalf("audit err: %q", auditErr)
	}
}
