package plugins

import (
	"strings"
	"testing"
)

func TestInstallPostRefuseTypography(t *testing.T) {
	if NoDepsSkippingConsentLine() != "--no-deps: skipping dependency consent; the plugin stays disabled." {
		t.Fatal("no-deps skip")
	}
	unavail := PluginUnavailableError("TESTONLY-p", "TESTONLY-load-fail")
	if unavail != "Plugin 'TESTONLY-p' is unavailable: TESTONLY-load-fail." {
		t.Fatalf("%q", unavail)
	}
	cant := CantInstallPluginError("TESTONLY-p", "TESTONLY-app unavailable")
	if !strings.HasPrefix(cant, "Can't install plugin 'TESTONLY-p': ") ||
		!strings.Contains(cant, "TESTONLY-app unavailable") {
		t.Fatalf("%q", cant)
	}
	pub := PluginNotPublishedError("TESTONLY-p", "TESTONLY-publish-fail")
	if pub != "Plugin 'TESTONLY-p' was not published: TESTONLY-publish-fail" {
		t.Fatalf("%q", pub)
	}
	deps := CouldNotPreparePluginDepsError("TESTONLY-p", "TESTONLY-deps")
	if deps != "Could not prepare TESTONLY-p's dependencies: TESTONLY-deps" {
		t.Fatalf("%q", deps)
	}
	if EnablePluginNowPrompt("TESTONLY-p") != "  Enable 'TESTONLY-p' now? [y/N]: " {
		t.Fatal("enable prompt")
	}
	if EnableMemoryProviderNowPrompt("TESTONLY-mem") != "  Use 'TESTONLY-mem' as the memory provider now? [y/N]: " {
		t.Fatal("memory prompt")
	}
	if PlanInstallEnablePrompt("TESTONLY-p", false) != EnablePluginNowPrompt("TESTONLY-p") {
		t.Fatal("plan enable")
	}
	if PlanInstallEnablePrompt("TESTONLY-m", true) != EnableMemoryProviderNowPrompt("TESTONLY-m") {
		t.Fatal("plan memory")
	}
}

func TestPlanInstallPostEnableGate(t *testing.T) {
	noDeps := PlanInstallPostEnableGate(true, nil, false, true, false, "TESTONLY-p")
	if noDeps.Outcome != InstallPostNoDepsSkip || noDeps.ShouldEnable ||
		len(noDeps.Lines) != 1 || noDeps.Lines[0] != NoDepsSkippingConsentLine() {
		t.Fatalf("%+v", noDeps)
	}
	active := PlanInstallPostEnableGate(false, nil, true, true, false, "TESTONLY-p")
	if active.Outcome != InstallPostAlreadyActive || active.ShouldEnable {
		t.Fatalf("%+v", active)
	}
	yes := true
	forced := PlanInstallPostEnableGate(false, &yes, false, false, false, "TESTONLY-p")
	if forced.Outcome != InstallPostForceEnable || !forced.ShouldEnable {
		t.Fatalf("%+v", forced)
	}
	no := false
	forcedOff := PlanInstallPostEnableGate(false, &no, false, true, false, "TESTONLY-p")
	if forcedOff.Outcome != InstallPostForceDisable || forcedOff.ShouldEnable {
		t.Fatalf("%+v", forcedOff)
	}
	nonTTY := PlanInstallPostEnableGate(false, nil, false, false, false, "TESTONLY-p")
	if nonTTY.Outcome != InstallPostForceDisable {
		t.Fatalf("%+v", nonTTY)
	}
	prompt := PlanInstallPostEnableGate(false, nil, false, true, true, "TESTONLY-mem")
	if prompt.Outcome != InstallPostWouldPrompt || len(prompt.Lines) != 1 ||
		prompt.Lines[0] != EnableMemoryProviderNowPrompt("TESTONLY-mem") {
		t.Fatalf("%+v", prompt)
	}
}
