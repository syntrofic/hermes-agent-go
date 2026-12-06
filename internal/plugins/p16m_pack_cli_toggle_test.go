package plugins

import (
	"strings"
	"testing"
)

func TestPackShowTrailingLines(t *testing.T) {
	if PackCLIUsageError() != "Error: Usage: hermes plugins pack {install|export|show}" {
		t.Fatal("usage")
	}
	if PackShowDryRunFooter() != "Dry run only. Install with `hermes plugins pack install ...`." {
		t.Fatal("footer")
	}
	one := PackShowUnresolvedWarning(1)
	if !strings.Contains(one, "1 entry could not be resolved") {
		t.Fatalf("%q", one)
	}
	many := PackShowUnresolvedWarning(3)
	if !strings.Contains(many, "3 entries could not be resolved") {
		t.Fatalf("%q", many)
	}
	none := PlanPackShowTrailingLines(0)
	if len(none) != 1 || none[0] != PackShowDryRunFooter() {
		t.Fatalf("%#v", none)
	}
	with := PlanPackShowTrailingLines(2)
	if len(with) != 2 || with[0] != PackShowUnresolvedWarning(2) || with[1] != PackShowDryRunFooter() {
		t.Fatalf("%#v", with)
	}
}

func TestPlanPackInstallAdmit(t *testing.T) {
	need := PlanPackInstallAdmit("TESTONLY-pack", 2, false, true)
	if need.Outcome != PackInstallNeedsTTY || need.Message != PackInstallNeedsTTYError() {
		t.Fatalf("%+v", need)
	}
	if !strings.Contains(need.Message, "no --yes in v1") {
		t.Fatalf("%q", need.Message)
	}
	abort := PlanPackInstallAdmit("TESTONLY-pack", 2, true, false)
	if abort.Outcome != PackInstallAborted || abort.Message != PackInstallAbortedMessage() {
		t.Fatalf("%+v", abort)
	}
	if abort.Prompt != PackInstallConfirmPrompt(2, "TESTONLY-pack") {
		t.Fatalf("prompt: %q", abort.Prompt)
	}
	ok := PlanPackInstallAdmit("TESTONLY-pack", 2, true, true)
	if ok.Outcome != PackInstallWouldPrompt || ok.Message != "" {
		t.Fatalf("%+v", ok)
	}
}

func TestPlanPackInstallResultAndExport(t *testing.T) {
	lines := PlanPackInstallResultLines(
		"TESTONLY-pack", 1,
		[]string{"TESTONLY-a"}, []string{"TESTONLY-err"},
	)
	if lines[0] != PackInstallSummaryLine("TESTONLY-pack", 1, 1) {
		t.Fatalf("%q", lines[0])
	}
	if lines[1] != PackInstallFailedRow("TESTONLY-a", "TESTONLY-err") {
		t.Fatalf("%q", lines[1])
	}
	if lines[2] != "Restart the gateway for the plugins to take effect:" ||
		lines[3] != "  hermes gateway restart" {
		t.Fatalf("%#v", lines)
	}
	noOK := PlanPackInstallResultLines("TESTONLY-pack", 0, nil, nil)
	if len(noOK) != 1 || !strings.Contains(noOK[0], "0 installed, 0 failed") {
		t.Fatalf("%#v", noOK)
	}
	if PackExportErrorLine("TESTONLY-boom") != "Error: Could not export pack: TESTONLY-boom" {
		t.Fatal("export err")
	}
	if PackExportWarningLine("TESTONLY-warn") != "Warning: TESTONLY-warn" {
		t.Fatal("export warn")
	}
}

func TestToggleAdmitAndLabels(t *testing.T) {
	open, msg := PlanToggleAdmit(false)
	if open || msg != ToggleNeedsTerminalMessage() {
		t.Fatalf("%v %q", open, msg)
	}
	open, msg = PlanToggleAdmit(true)
	if !open || msg != "" {
		t.Fatalf("%v %q", open, msg)
	}
	if PluginToggleLabel("TESTONLY-p", "", "user") != "TESTONLY-p" {
		t.Fatal("plain")
	}
	if PluginToggleLabel("TESTONLY-p", "desc", "user") != "TESTONLY-p — desc" {
		t.Fatal("desc")
	}
	if PluginToggleLabel("TESTONLY-p", "desc", "bundled") != "TESTONLY-p — desc [bundled]" {
		t.Fatal("bundled")
	}
	if ProviderCategoryDefaultItem("built-in") != "built-in (default)" {
		t.Fatal("default item")
	}
	if ProviderCategoryNotFoundSuffix("TESTONLY-missing") != "TESTONLY-missing (not found)" {
		t.Fatal("not found")
	}
}
