package plugins

import (
	"strings"
	"testing"
)

func TestInstallPhaseIDs(t *testing.T) {
	if !ValidInstallPhase(InstallPhaseDownloading) ||
		!ValidInstallPhase(InstallPhasePythonPackages) ||
		!ValidInstallPhase(InstallPhaseLoadingTools) {
		t.Fatal("official phases")
	}
	if ValidInstallPhase("TESTONLY-bogus") || ValidInstallPhase("") {
		t.Fatal("reject unknown")
	}
	if InstallPhaseDownloading != "downloading" ||
		InstallPhasePythonPackages != "python_packages" ||
		InstallPhaseLoadingTools != "loading_tools" {
		t.Fatal("ids")
	}
}

func TestAlreadyExistsAndPinnedRefuse(t *testing.T) {
	got := AlreadyExistsPluginError("TESTONLY-p", "")
	if !strings.Contains(got, "already exists") || !strings.Contains(got, "`hermes plugins update TESTONLY-p`") {
		t.Fatalf("%q", got)
	}
	custom := AlreadyExistsPluginError("TESTONLY-p", "TESTONLY-hermes")
	if !strings.Contains(custom, "`TESTONLY-hermes plugins update TESTONLY-p`") {
		t.Fatalf("%q", custom)
	}
	pin := AlreadyPinnedPluginError("TESTONLY-p")
	if !strings.Contains(pin, "is pinned") || !strings.Contains(pin, "--ref <40-character commit SHA>") {
		t.Fatalf("%q", pin)
	}
	if !strings.Contains(NoDepsActiveReplaceError(), "--no-deps cannot replace an active plugin") {
		t.Fatal("no-deps")
	}
}

func TestEnableRefusedResult(t *testing.T) {
	plain := EnableRefusedResult("TESTONLY-p", "TESTONLY-admission", false)
	if plain["ok"] != false || plain["enabled"] != false || plain["plugin_name"] != "TESTONLY-p" {
		t.Fatalf("%#v", plain)
	}
	if plain["error"] != "enable refused: TESTONLY-admission" {
		t.Fatalf("error: %#v", plain["error"])
	}
	if _, has := plain["raced"]; has {
		t.Fatal("raced absent")
	}
	raced := EnableRefusedResult("TESTONLY-p", "TESTONLY-race", true)
	if raced["raced"] != true {
		t.Fatalf("%#v", raced)
	}
	ok := EnablePlacedOKResult(true)
	if ok["enabled"] != true || len(ok) != 1 {
		t.Fatalf("%#v", ok)
	}
	off := EnablePlacedOKResult(false)
	if off["enabled"] != false {
		t.Fatalf("%#v", off)
	}
}

func TestDashboardInstallOKResult(t *testing.T) {
	res := DashboardInstallOKResult(
		"TESTONLY-p",
		[]string{"TESTONLY-warn"},
		[]string{"TESTONLY-dep>=1"},
		[]string{"TESTONLY_ENV_KEY"},
		[]string{"TESTONLY-issue"},
		"/TESTONLY/plugins/TESTONLY-p/after-install.md",
		true,
		false,
		map[string]any{"gateway_reloaded": false, "activation": nil, "restart_required": false},
	)
	if res["ok"] != true || res["plugin_name"] != "TESTONLY-p" || res["enabled"] != true {
		t.Fatalf("%#v", res)
	}
	if _, has := res["kept_disabled"]; has {
		t.Fatal("kept_disabled absent when false")
	}
	missing, _ := res["missing_env"].([]string)
	if len(missing) != 1 || missing[0] != "TESTONLY_ENV_KEY" {
		t.Fatalf("missing_env names only: %#v", missing)
	}
	if res["after_install_path"] != "/TESTONLY/plugins/TESTONLY-p/after-install.md" {
		t.Fatalf("path fixture: %#v", res["after_install_path"])
	}

	kept := DashboardInstallOKResult("TESTONLY-p", nil, nil, nil, nil, "", false, true, nil)
	if kept["kept_disabled"] != true || kept["enabled"] != false {
		t.Fatalf("kept: %#v", kept)
	}
	if kept["after_install_path"] != nil {
		t.Fatalf("nil after path: %#v", kept["after_install_path"])
	}
	w, _ := kept["warnings"].([]string)
	if w == nil || len(w) != 0 {
		t.Fatalf("empty warnings: %#v", kept["warnings"])
	}
}

func TestDashboardUpdateScanBlockedAndConsentDeltaLines(t *testing.T) {
	blocked := DashboardUpdateScanBlockedResult(
		"TESTONLY-p", "TESTONLY-blocked", "caution",
		[]ScanFindingFixture{{PatternID: "TESTONLY-pattern-1", Severity: "high"}},
	)
	if blocked["ok"] != false || blocked["scan_blocked"] != true || blocked["name"] != "TESTONLY-p" {
		t.Fatalf("%#v", blocked)
	}
	findings, _ := blocked["scan_findings"].([]map[string]any)
	if len(findings) != 1 || findings[0]["pattern_id"] != "TESTONLY-pattern-1" {
		t.Fatalf("pattern_id only check: %#v", findings)
	}
	// ensure description key may exist on fixture shape but we never assert/print match body
	if _, hasDesc := findings[0]["description"]; hasDesc {
		// official includes description field key; value must stay TESTONLY if present
		_ = hasDesc
	}

	consent := ConsentRequiredWithDeltaLines(
		"TESTONLY-widen", "TESTONLY-p", "abcdef01",
		map[string][]string{"tools": {"TESTONLY-tool"}},
	)
	if consent["consent_required"] != true || consent["ok"] != false {
		t.Fatalf("%#v", consent)
	}
	lines, _ := consent["delta_lines"].([]string)
	if len(lines) != 1 || lines[0] != "tools: TESTONLY-tool" {
		t.Fatalf("delta_lines: %#v", lines)
	}
	nilDelta := ConsentRequiredWithDeltaLines("x", "TESTONLY-p", "sha", nil)
	if _, has := nilDelta["delta_lines"]; has {
		t.Fatal("no delta_lines when delta nil")
	}
}
