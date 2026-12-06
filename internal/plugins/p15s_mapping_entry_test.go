package plugins

import (
	"strings"
	"testing"
)

func TestPlanTrackMappingEntryAndRestore(t *testing.T) {
	base := map[string]string{"demo": "old"}
	plan := PlanTrackMappingEntry(base, "demo", "new", true, "", false)
	if plan.Mapping["demo"] != "new" || !plan.PreviousOK || plan.Previous != "old" {
		t.Fatalf("%+v", plan)
	}
	if base["demo"] != "old" {
		t.Fatal("immutability")
	}
	restored, ok := ApplyMappingEntryRestore(plan, "new")
	if !ok || restored["demo"] != "old" {
		t.Fatalf("%v %v", restored, ok)
	}
	// current no longer matches → no restore
	_, ok = ApplyMappingEntryRestore(plan, "other")
	if ok {
		t.Fatal("stale current")
	}

	// UNSET on missing key → previousOK false → restore pops
	plan2 := PlanTrackMappingEntry(map[string]string{}, "fresh", "entry", true, "", false)
	if plan2.PreviousOK {
		t.Fatal("absent prev")
	}
	restored, ok = ApplyMappingEntryRestore(plan2, "entry")
	if !ok {
		t.Fatal("restore")
	}
	if _, exists := restored["fresh"]; exists {
		t.Fatal("pop")
	}

	// Explicit previous=absent (approval_transport path)
	plan3 := PlanTrackMappingEntry(map[string]string{}, "a", "e", false, "", false)
	if plan3.PreviousOK {
		t.Fatal("explicit absent")
	}
	dbg := PlanRegisterEntryDebug("Plugin %s registered system prompt section: %s", "TESTONLY-plug", "demo")
	if dbg != "Plugin TESTONLY-plug registered system prompt section: demo" {
		t.Fatalf("%q", dbg)
	}
}

func TestSectionApprovalContextAdmitTypography(t *testing.T) {
	adm := AdmitSystemPromptSection("demo", true, "after_memory", 100)
	if !adm.OK || adm.ErrorText != "" {
		t.Fatalf("%+v", adm)
	}
	adm = AdmitSystemPromptSection("BAD", true, "after_memory", 100)
	if adm.OK || adm.ErrorText != SystemPromptSectionIDError() {
		t.Fatalf("%+v", adm)
	}
	adm = AdmitSystemPromptSection("demo", false, "after_memory", 100)
	if adm.OK || adm.ErrorText != SystemPromptSectionContentTypeError() {
		t.Fatalf("%+v", adm)
	}
	adm = AdmitSystemPromptSection("demo", true, "elsewhere", 100)
	if adm.OK || adm.ErrorText != SystemPromptSectionPositionError() ||
		!strings.Contains(adm.ErrorText, "after_memory") {
		t.Fatalf("%+v", adm)
	}
	adm = AdmitSystemPromptSection("demo", true, "after_memory", 0)
	if adm.OK || adm.ErrorText != SystemPromptSectionMaxCharsError() {
		t.Fatalf("%+v", adm)
	}
	adm = AdmitSystemPromptSection("demo", true, "after_memory", MaxSystemPromptSectionChars+1)
	if adm.OK {
		t.Fatal("over max")
	}
	clash := SystemPromptSectionAlreadyRegisteredError("demo", "TESTONLY-other")
	if clash != "system prompt section 'demo' is already registered by plugin 'TESTONLY-other'" {
		t.Fatalf("%q", clash)
	}

	clean, err := AdmitApprovalTransportName("  My-Gate  ", true)
	if err != "" || clean != "my-gate" {
		t.Fatalf("%q %q", clean, err)
	}
	_, err = AdmitApprovalTransportName("builtin", true)
	if err != "approval transport name 'builtin' is reserved" {
		t.Fatalf("%q", err)
	}
	_, err = AdmitApprovalTransportName("Bad Name", true)
	if err != "approval transport name must match [a-z0-9][a-z0-9_-]{0,63}" {
		t.Fatalf("%q", err)
	}
	_, err = AdmitApprovalTransportName("ok", false)
	if err != "approval transport present_fn must be callable" {
		t.Fatalf("%q", err)
	}
	dup := ApprovalTransportAlreadyRegisteredError("my-gate", "TESTONLY-owner")
	if dup != "approval transport 'my-gate' is already registered by 'TESTONLY-owner'" {
		t.Fatalf("%q", dup)
	}

	if !ShouldRefuseSecondContextEngine(true) || ShouldRefuseSecondContextEngine(false) {
		t.Fatal("refuse gate")
	}
	w := ContextEngineAlreadyRegisteredWarning("TESTONLY-plug")
	if !strings.Contains(w, "Only one context engine plugin is allowed") ||
		!strings.Contains(w, "TESTONLY-plug") {
		t.Fatalf("%q", w)
	}
}
