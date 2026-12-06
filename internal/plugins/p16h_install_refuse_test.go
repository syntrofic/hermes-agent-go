package plugins

import (
	"strings"
	"testing"
)

func TestKnownIssueWarnings(t *testing.T) {
	if KnownIssueWarnings(nil) != nil || KnownIssueWarnings([]string{}) != nil {
		t.Fatal("empty")
	}
	got := KnownIssueWarnings([]string{"TESTONLY-issue-A", "TESTONLY-issue-B"})
	if len(got) != 2 || got[0] != "Known issue: TESTONLY-issue-A" || got[1] != "Known issue: TESTONLY-issue-B" {
		t.Fatalf("%#v", got)
	}
}

func TestInspectedPinAndSourceMovedTypography(t *testing.T) {
	pin := InspectedPinMismatchError(
		"aaaaaaaaaaaapinrequested",
		"bbbbbbbbbbbbinspectedsha",
	)
	if !strings.Contains(pin, "pinned to commit aaaaaaaaaaaa") {
		t.Fatalf("pin short: %q", pin)
	}
	if !strings.Contains(pin, "not the commit bbbbbbbbbbbb") {
		t.Fatalf("reviewed short: %q", pin)
	}
	if !strings.Contains(pin, "Reinstall it with that pin") {
		t.Fatalf("pin advice: %q", pin)
	}

	moved := PluginSourceMovedError(
		"ccccccccccccHEADSHAHERE",
		"ddddddddddddREVIEWEDHERE",
	)
	if !strings.Contains(moved, "now at commit cccccccccccc") || !strings.Contains(moved, "not dddddddddddd") {
		t.Fatalf("moved: %q", moved)
	}
	if !strings.Contains(moved, "Re-open the install dialog") {
		t.Fatalf("moved advice: %q", moved)
	}
}

func TestPlanInspectedCloneAdmit(t *testing.T) {
	pass := PlanInspectedCloneAdmit("", "any", "any", false)
	if pass.Outcome != InspectedClonePassthrough {
		t.Fatalf("passthrough: %+v", pass)
	}

	mismatch := PlanInspectedCloneAdmit(
		"bbbbbbbbbbbbinspected",
		"aaaaaaaaaaaarequested",
		"bbbbbbbbbbbbinspected",
		false,
	)
	if mismatch.Outcome != InspectedClonePinMismatch || mismatch.Message == "" {
		t.Fatalf("pin mismatch: %+v", mismatch)
	}

	// catalog_pin skips pin≠reviewed check
	catOK := PlanInspectedCloneAdmit(
		"bbbbbbbbbbbbinspected",
		"aaaaaaaaaaaarequested",
		"bbbbbbbbbbbbinspected",
		true,
	)
	if catOK.Outcome != InspectedCloneOK {
		t.Fatalf("catalog pin skip: %+v", catOK)
	}

	moved := PlanInspectedCloneAdmit(
		"ddddddddddddreviewed",
		"",
		"ccccccccccccheadsha",
		false,
	)
	if moved.Outcome != InspectedCloneSourceMoved || !strings.Contains(moved.Message, "source changed") {
		t.Fatalf("source moved: %+v", moved)
	}

	ok := PlanInspectedCloneAdmit(
		"eeeeeeeeeeeeexactsha",
		"eeeeeeeeeeeeexactsha",
		"eeeeeeeeeeeeexactsha",
		false,
	)
	if ok.Outcome != InspectedCloneOK || ok.Message != "" {
		t.Fatalf("ok: %+v", ok)
	}
}

func TestInstallOperationErrorResult(t *testing.T) {
	plain := InstallOperationErrorResult("TESTONLY-err", false)
	if plain["ok"] != false || plain["error"] != "TESTONLY-err" {
		t.Fatalf("%#v", plain)
	}
	if _, has := plain["source_moved"]; has {
		t.Fatal("source_moved must be absent when false")
	}

	moved := InstallOperationErrorResult(PluginSourceMovedError("aaa", "bbb"), true)
	if moved["source_moved"] != true || moved["ok"] != false {
		t.Fatalf("%#v", moved)
	}
}

func TestOutsideCatalogLinkAndForeignCheckout(t *testing.T) {
	out := OutsideCatalogLinkError(
		"TESTONLY-p",
		"/TESTONLY/plugins/TESTONLY-p",
		"/TESTONLY/outside/checkout",
	)
	if !strings.Contains(out, "already installed outside the catalog") {
		t.Fatalf("%q", out)
	}
	if !strings.Contains(out, "Delete that link to install the catalog version") {
		t.Fatalf("%q", out)
	}

	foreign := ForeignCheckoutError("/TESTONLY/plugins/TESTONLY-p", "/TESTONLY/home")
	if !strings.Contains(foreign, "is not its own git checkout") || !strings.Contains(foreign, "/TESTONLY/home") {
		t.Fatalf("%q", foreign)
	}
	none := ForeignCheckoutError("/TESTONLY/plugins/TESTONLY-p", "")
	if !strings.Contains(none, "no repository") {
		t.Fatalf("%q", none)
	}
}

func TestScanDecisionTypography(t *testing.T) {
	if ScanDecisionBanner() != "⚠ Security scan flagged this plugin:" {
		t.Fatal("banner")
	}
	if ScanAnywayPrompt("Install") != "  Install anyway? Only continue if you trust the source. [y/N]: " {
		t.Fatal("install prompt")
	}
	if ScanAnywayPrompt("Update") != "  Update anyway? Only continue if you trust the source. [y/N]: " {
		t.Fatal("update prompt")
	}
	if ScanAnywayPrompt("") != "  Install anyway? Only continue if you trust the source. [y/N]: " {
		t.Fatal("default verb")
	}
	if PlanScanDecision(false, true) || PlanScanDecision(true, false) {
		t.Fatal("must refuse without TTY+yes")
	}
	if !PlanScanDecision(true, true) {
		t.Fatal("TTY+yes admits")
	}
}

func TestCatalogMissingInstallError(t *testing.T) {
	got := CatalogMissingInstallError("TESTONLY-missing")
	if got != "'TESTONLY-missing' is not in the Hermes plugin catalog." {
		t.Fatalf("%q", got)
	}
	env := InstallOperationErrorResult(got, false)
	if env["ok"] != false || env["error"] != got {
		t.Fatalf("%#v", env)
	}
}
