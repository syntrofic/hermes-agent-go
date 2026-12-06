package plugins

import (
	"strings"
	"testing"
)


func TestUpdateKindLabel(t *testing.T) {
	if UpdateKindLabel("catalog") != "catalog re-pin" {
		t.Fatal("catalog")
	}
	if UpdateKindLabel("git") != "git pull" {
		t.Fatal("git")
	}
	if UpdateKindLabel("pip") != "" || IsUpdateMovableKlass("pip") {
		t.Fatal("pip not movable")
	}
	if !IsUpdateMovableKlass("catalog") || !IsUpdateMovableKlass("git") {
		t.Fatal("movable")
	}
}

func TestPlanUpdateAllSkipReasonTypography(t *testing.T) {
	if PlanUpdateAllSkipNeedsFixing("TESTONLY-mismatch") != "needs fixing: TESTONLY-mismatch" {
		t.Fatal("needs fixing")
	}
	held := PlanUpdateAllSkipHeldHermes("needs Hermes >=9.9.9; this is 0.23.6")
	if !strings.Contains(held, "update available after updating Hermes (") {
		t.Fatalf("held: %q", held)
	}
	if PlanUpdateAllSkipPipDistribution("pip") != "pip distribution; Hermes does not upgrade it" {
		t.Fatal("pip")
	}
	if PlanUpdateAllSkipUnknown("") != "update status unknown" {
		t.Fatal("unknown")
	}
	if PlanUpdateAllSkipUnknown("TESTONLY-why") != "TESTONLY-why" {
		t.Fatal("reason passthrough")
	}
}

func TestPlanUpdateAllBranches(t *testing.T) {
	trueV, falseV := true, false
	installs := map[string]map[string]any{
		"TESTONLY-held": {
			"pinned": true,
			"catalog": map[string]any{"name": "TESTONLY-held", "pin": ""},
		},
	}
	results := []CheckResult{
		{Name: "TESTONLY-trust", Klass: "git", NeedsTrusting: "TESTONLY-mismatch"},
		{Name: "TESTONLY-hermes", Klass: "catalog", UpdateAvailable: &trueV, MinHermes: ">=9.9.9", Latest: "newsha"},
		{Name: "TESTONLY-held", Klass: "catalog", UpdateAvailable: &trueV, Latest: "newsha"},
		{Name: "TESTONLY-git", Klass: "git", UpdateAvailable: &trueV, Current: "oldsha0000001", Latest: "newsha0000002"},
		{Name: "TESTONLY-cat", Klass: "catalog", UpdateAvailable: &trueV, Current: "aaaaaaaaaaaa", Latest: "bbbbbbbbbbbb"},
		{Name: "TESTONLY-pip", Klass: "pip", UpdateAvailable: &trueV, Latest: "2.0.0"},
		{Name: "TESTONLY-unk", Klass: "manual", UpdateAvailable: nil, Reason: ""},
		{Name: "TESTONLY-pin", Klass: "git", UpdateAvailable: &falseV, Reason: "pinned @ abcdef012345"},
		{Name: "TESTONLY-ok", Klass: "git", UpdateAvailable: &falseV},
	}
	plan := PlanUpdateAll(results, installs, "0.23.6")
	if len(plan.Movable) != 2 {
		t.Fatalf("movable=%d %#v", len(plan.Movable), plan.Movable)
	}
	if plan.Movable[0].Name != "TESTONLY-git" || plan.Movable[1].Name != "TESTONLY-cat" {
		t.Fatalf("movable names: %#v", plan.Movable)
	}
	if plan.Current != 1 {
		t.Fatalf("current=%d", plan.Current)
	}
	if len(plan.Skipped) != 6 {
		t.Fatalf("skipped=%d %#v", len(plan.Skipped), plan.Skipped)
	}
	byName := map[string]string{}
	for _, s := range plan.Skipped {
		byName[s.Row.Name] = s.Reason
	}
	if byName["TESTONLY-trust"] != "needs fixing: TESTONLY-mismatch" {
		t.Fatalf("trust: %q", byName["TESTONLY-trust"])
	}
	if !strings.HasPrefix(byName["TESTONLY-hermes"], "update available after updating Hermes (") {
		t.Fatalf("hermes: %q", byName["TESTONLY-hermes"])
	}
	if !strings.Contains(byName["TESTONLY-hermes"], "needs Hermes >=9.9.9; this is 0.23.6") {
		t.Fatalf("hermes detail: %q", byName["TESTONLY-hermes"])
	}
	if !strings.Contains(byName["TESTONLY-held"], "held with --ref") {
		t.Fatalf("held: %q", byName["TESTONLY-held"])
	}
	if byName["TESTONLY-pip"] != "pip distribution; Hermes does not upgrade it" {
		t.Fatalf("pip: %q", byName["TESTONLY-pip"])
	}
	if byName["TESTONLY-unk"] != "update status unknown" {
		t.Fatalf("unk: %q", byName["TESTONLY-unk"])
	}
	if byName["TESTONLY-pin"] != "pinned @ abcdef012345" {
		t.Fatalf("pin: %q", byName["TESTONLY-pin"])
	}
}

func TestPlanUpdateAllSatisfiedMinHermesIsMovable(t *testing.T) {
	trueV := true
	results := []CheckResult{
		{Name: "TESTONLY-ok", Klass: "git", UpdateAvailable: &trueV, MinHermes: ">=0.1.0", Latest: "x"},
	}
	plan := PlanUpdateAll(results, nil, "0.23.6")
	if len(plan.Movable) != 1 || len(plan.Skipped) != 0 {
		t.Fatalf("expected movable when min satisfied: %+v", plan)
	}
}

func TestUpdateAllCLITypography(t *testing.T) {
	if UpdateAllCheckingLine() != "Checking installed plugins for updates..." {
		t.Fatal("checking")
	}
	if UpdateAllNoneToApplyLine() != "✓ No plugin updates to apply." {
		t.Fatal("none")
	}
	if !strings.Contains(UpdateAllNoTTYRefuse(3), "these 3 plugin(s)") {
		t.Fatal("no tty")
	}
	if UpdateAllCancelledLine() != "Cancelled. Nothing was updated." {
		t.Fatal("cancel")
	}
	if UpdateAllConfirmPrompt(2) != "Update all 2? [Y/n]: " {
		t.Fatal("prompt")
	}
	line := FormatUpdateAllSkipLine("TESTONLY-a", "pip", "pip distribution; Hermes does not upgrade it")
	if line != "skipped TESTONLY-a (pip): pip distribution; Hermes does not upgrade it" {
		t.Fatalf("skip line: %q", line)
	}
	esc := FormatUpdateAllSkipLineEscaped("a<b>", "git", "x&y")
	if !strings.Contains(esc, "a&lt;b&gt;") || !strings.Contains(esc, "x&amp;y") {
		t.Fatalf("escape: %q", esc)
	}
	row := CheckResult{Name: "TESTONLY-g", Klass: "git", Current: "0123456789abcdef", Latest: "fedcba9876543210"}
	got := FormatUpdateAllMovableRow(1, row)
	if got != "1\tTESTONLY-g\t0123456789ab\tfedcba987654\tgit pull" {
		t.Fatalf("movable row: %q", got)
	}
	empty := FormatUpdateAllMovableRow(2, CheckResult{Name: "TESTONLY-c", Klass: "catalog"})
	if empty != "2\tTESTONLY-c\t-\t-\tcatalog re-pin" {
		t.Fatalf("empty sha: %q", empty)
	}
}

func TestShortUpdateFailureAndSummary(t *testing.T) {
	if ShortUpdateFailureDetail("first\nsecond") != "first" {
		t.Fatal("first line")
	}
	long := strings.Repeat("a", 250)
	got := ShortUpdateFailureDetail(long)
	if len(got) != 200 || !strings.HasSuffix(got, "...") {
		t.Fatalf("trunc: len=%d %q", len(got), got[:20])
	}
	if UpdateAllSummaryMark("updated") != "✓ updated" {
		t.Fatal("mark")
	}
	sum := FormatUpdateAllSummaryLine("failed", "TESTONLY-x", "not applied: widen")
	if sum != "  ✗ failed  TESTONLY-x  not applied: widen" {
		t.Fatalf("sum: %q", sum)
	}
	if UpdateAllSectionHeader("TESTONLY-x") != "── TESTONLY-x" {
		t.Fatal("section")
	}
}
