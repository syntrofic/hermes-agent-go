package plugins

import (
	"strings"
	"testing"
)

func TestConsentRefusalCodes(t *testing.T) {
	inv := ConsentRefusalInvalidDeclaration("TESTONLY-bad-spec")
	if inv.Text != "invalid Python dependency declaration: TESTONLY-bad-spec" || inv.FailureClass != "manifest_invalid" {
		t.Fatalf("invalid: %+v", inv)
	}
	ni := ConsentRefusalNonInteractive()
	if ni.FailureClass != "non_interactive" || !strings.Contains(ni.Text, "non-interactive") {
		t.Fatalf("non_interactive: %+v", ni)
	}
	dec := ConsentRefusalDeclined()
	if dec.FailureClass != "deps_declined" || !strings.Contains(dec.Text, "declined") {
		t.Fatalf("declined: %+v", dec)
	}
}

func TestPlanConsentPythonDeps(t *testing.T) {
	deps := []string{"TESTONLY-pkg>=1.0"}
	yes := PlanConsentPythonDeps("TESTONLY-p", deps, true, false, false)
	if !yes.Consented || yes.Refusal != nil {
		t.Fatal("assume_yes should consent")
	}
	if yes.Lines[0] != ConsentPythonDepsHeader("TESTONLY-p") {
		t.Fatalf("header: %q", yes.Lines[0])
	}
	if yes.Lines[1] != "  - TESTONLY-pkg>=1.0" {
		t.Fatalf("bullet: %q", yes.Lines[1])
	}
	if yes.Lines[len(yes.Lines)-1] != ConsentPythonDepsAssumeYesLine() {
		t.Fatalf("assume_yes line: %q", yes.Lines[len(yes.Lines)-1])
	}

	empty := PlanConsentPythonDeps("TESTONLY-p", nil, true, true, true)
	if empty.Lines[1] != ConsentPythonDepsPyprojectPlaceholder() {
		t.Fatalf("placeholder: %q", empty.Lines[1])
	}

	nonTTY := PlanConsentPythonDeps("TESTONLY-p", deps, false, false, false)
	if nonTTY.Consented || nonTTY.Refusal == nil || nonTTY.Refusal.FailureClass != "non_interactive" {
		t.Fatalf("nonTTY: %+v", nonTTY)
	}
	if nonTTY.Lines[len(nonTTY.Lines)-1] != ConsentPythonDepsNonInteractiveSkip() {
		t.Fatalf("nonTTY skip: %q", nonTTY.Lines[len(nonTTY.Lines)-1])
	}

	decline := PlanConsentPythonDeps("TESTONLY-p", deps, false, true, false)
	if decline.Consented || decline.Refusal == nil || decline.Refusal.FailureClass != "deps_declined" {
		t.Fatalf("decline: %+v", decline)
	}
	if decline.Lines[len(decline.Lines)-1] != ConsentPythonDepsDeclinedSkip() {
		t.Fatalf("decline skip: %q", decline.Lines[len(decline.Lines)-1])
	}

	accept := PlanConsentPythonDeps("TESTONLY-p", deps, false, true, true)
	if !accept.Consented || accept.Refusal != nil {
		t.Fatal("accept should consent without install")
	}
	if ConsentPythonDepsPrompt() != "  Prepare these with Hermes through PM now? [y/N]: " {
		t.Fatal("prompt")
	}
}

func TestNodeDepsTypography(t *testing.T) {
	if NodeDepsHeader("TESTONLY-p") != "TESTONLY-p declares Node dependencies (package.json)." {
		t.Fatal("header")
	}
	if NodeDepsHeader("") != "this plugin declares Node dependencies (package.json)." {
		t.Fatal("default name")
	}
	if NodeDepsPrompt() != "  Install them into the plugin's own node_modules now? [y/N]: " {
		t.Fatal("prompt")
	}
	if NodeDepsSkippedLine() != "Skipped Node deps — run `hermes plugins install` again to retry." {
		t.Fatal("skip")
	}
	if NodeDepsWarningLine("TESTONLY-reason") != "⚠ Node deps: TESTONLY-reason" {
		t.Fatal("warn")
	}
}

func TestInspectPayloadShaping(t *testing.T) {
	fail := InspectFailurePayload("TESTONLY-err", nil, false)
	if fail["ok"] != false || fail["agent"] != false || fail["desktop"] != false {
		t.Fatalf("fail flags: %#v", fail)
	}
	if fail["error"] != "TESTONLY-err" || fail["insecure"] != false {
		t.Fatalf("fail fields: %#v", fail)
	}
	w, _ := fail["warnings"].([]string)
	if w == nil || len(w) != 0 {
		t.Fatalf("empty warnings: %#v", fail["warnings"])
	}

	insecFail := InspectFailurePayload("TESTONLY-clone-fail", []string{InsecureCloneInspectWarning()}, true)
	if insecFail["insecure"] != true {
		t.Fatal("insecure flag")
	}
	iw, _ := insecFail["warnings"].([]string)
	if len(iw) != 1 || iw[0] != InsecureCloneInspectWarning() {
		t.Fatalf("warnings: %#v", iw)
	}

	ok := InspectSuccessPayload(true, true, "TESTONLY-agent", "TESTONLY-desk", "TESTONLY-sha", nil, false)
	if ok["ok"] != true || ok["agent"] != true || ok["desktop"] != true {
		t.Fatalf("ok flags: %#v", ok)
	}
	if ok["agent_name"] != "TESTONLY-agent" || ok["desktop_name"] != "TESTONLY-desk" || ok["sha"] != "TESTONLY-sha" {
		t.Fatalf("ok ids: %#v", ok)
	}
	if ok["insecure"] != false {
		t.Fatal("secure")
	}

	noDesk := InspectSuccessPayload(true, false, "TESTONLY-agent", "", "TESTONLY-sha", nil, false)
	if noDesk["desktop_name"] != nil {
		t.Fatalf("desktop_name nil: %#v", noDesk["desktop_name"])
	}
}

func TestPlanInspectSourceEarly(t *testing.T) {
	missing := PlanInspectSourceEarly("", true, "TESTONLY-missing", "", "", false, false, "", "", "", false)
	if missing["ok"] != false || missing["error"] != "'TESTONLY-missing' is not in the Hermes plugin catalog." {
		t.Fatalf("catalog missing: %#v", missing)
	}

	resolve := PlanInspectSourceEarly("", false, "", "TESTONLY-bad-url", "", false, false, "", "", "", false)
	if resolve["ok"] != false || resolve["error"] != "TESTONLY-bad-url" || resolve["insecure"] != false {
		t.Fatalf("resolve: %#v", resolve)
	}

	insecURL := "http://example.invalid/TESTONLY.git"
	removed := PlanInspectSourceEarly(insecURL, false, "", "", "TESTONLY-removed", false, false, "", "", "", false)
	if removed["ok"] != false || removed["insecure"] != true {
		t.Fatalf("removed: %#v", removed)
	}
	rw, _ := removed["warnings"].([]string)
	if len(rw) != 1 || rw[0] != InsecureCloneInspectWarning() {
		t.Fatalf("removed warnings: %#v", rw)
	}

	none := PlanInspectSourceEarly(insecURL, false, "", "", "", false, false, "", "", "", true)
	if none["ok"] != false || none["error"] != "No agent or desktop plugin artifacts found in this repository." {
		t.Fatalf("no artifacts: %#v", none)
	}
	if none["insecure"] != true {
		t.Fatal("no artifacts insecure")
	}

	secure := PlanInspectSourceEarly(
		"https://example.invalid/TESTONLY.git", false, "", "", "",
		true, false, "TESTONLY-agent", "", "TESTONLY-sha", false)
	if secure["ok"] != true || secure["insecure"] != false || secure["agent_name"] != "TESTONLY-agent" {
		t.Fatalf("secure ok: %#v", secure)
	}
	sw, _ := secure["warnings"].([]string)
	if len(sw) != 0 {
		t.Fatalf("secure warnings: %#v", sw)
	}

	insecOK := PlanInspectSourceEarly(
		insecURL, false, "", "", "",
		true, true, "TESTONLY-agent", "TESTONLY-desk", "TESTONLY-sha", false)
	if insecOK["ok"] != true || insecOK["insecure"] != true {
		t.Fatalf("insec ok: %#v", insecOK)
	}
	ow, _ := insecOK["warnings"].([]string)
	if len(ow) != 1 || ow[0] != InsecureCloneInspectWarning() {
		t.Fatalf("insec ok warnings: %#v", ow)
	}
}

func TestPlanOfferSettingsPanelLines(t *testing.T) {
	fields := []map[string]any{
		{"label": "API key", "masked": true, "has_value": false, "required": true, "type": "string"},
		{"label": "Enabled", "value": true, "required": false},
	}
	lines := PlanOfferSettingsPanelLines("TESTONLY-p", fields)
	if lines[0] != OfferSettingsHeader("TESTONLY-p") {
		t.Fatalf("header: %q", lines[0])
	}
	if lines[1] != "  API key: not set  (required)" {
		t.Fatalf("secret row must not echo value: %q", lines[1])
	}
	if lines[2] != "  Enabled: on" {
		t.Fatalf("bool row: %q", lines[2])
	}
	if lines[3] != OfferSettingsStillNeeded([]string{"API key"}) {
		t.Fatalf("still needed: %q", lines[3])
	}
	if lines[4] != OfferSettingsEditPrompt(true) {
		t.Fatalf("prompt: %q", lines[4])
	}

	filled := []map[string]any{
		{"label": "API key", "masked": true, "has_value": true, "required": true},
	}
	okLines := PlanOfferSettingsPanelLines("TESTONLY-p", filled)
	if okLines[1] != "  API key: set  (required)" {
		t.Fatalf("set secret: %q", okLines[1])
	}
	for _, ln := range okLines {
		if strings.Contains(ln, "Still needed:") {
			t.Fatalf("unexpected still needed: %q", ln)
		}
	}
	if okLines[len(okLines)-1] != OfferSettingsEditPrompt(false) {
		t.Fatalf("y/N prompt: %q", okLines[len(okLines)-1])
	}
}
