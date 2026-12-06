package plugins

import (
	"strings"
	"testing"
)

func TestManifestVersionError(t *testing.T) {
	if ManifestVersionError(nil, "TESTONLY-p", "0.23.6") != "" {
		t.Fatal("empty")
	}
	ok := ManifestVersionError(map[string]any{"manifest_version": 2}, "TESTONLY-p", "0.23.6")
	if ok != "" {
		t.Fatalf("v2 ok: %q", ok)
	}
	hermes := ManifestVersionError(map[string]any{"requires_hermes": ">=9.9.9"}, "TESTONLY-p", "0.23.6")
	if !strings.HasPrefix(hermes, "Plugin 'TESTONLY-p' requires hermes >=9.9.9, running 0.23.6") {
		t.Fatalf("hermes: %q", hermes)
	}
	bad := ManifestVersionError(map[string]any{"manifest_version": "nope"}, "TESTONLY-p", "0.23.6")
	if !strings.Contains(bad, "has invalid manifest_version 'nope'") {
		t.Fatalf("invalid: %q", bad)
	}
	new := ManifestVersionError(map[string]any{"manifest_version": 99}, "TESTONLY-p", "0.23.6")
	if !strings.Contains(new, "requires manifest_version 99") || !strings.Contains(new, "supports up to 2") {
		t.Fatalf("too new: %q", new)
	}
	wrapped := CheckManifestVersionError(map[string]any{"manifest_version": 99}, "TESTONLY-p", "0.23.6", "hermes update")
	if !strings.HasSuffix(wrapped, "Run hermes update to update Hermes.") {
		t.Fatalf("wrapped: %q", wrapped)
	}
	if CheckManifestVersionError(map[string]any{"manifest_version": 1}, "TESTONLY-p", "0.23.6", "") != "" {
		t.Fatal("v1 ok")
	}
}

func TestInsecureCloneWarnings(t *testing.T) {
	if !IsInsecureCloneURL("http://example.invalid/TESTONLY.git") || !IsInsecureCloneURL("file:///TESTONLY/repo") {
		t.Fatal("insecure detect")
	}
	if IsInsecureCloneURL("https://example.invalid/TESTONLY.git") || IsInsecureCloneURL("git@example.invalid:TESTONLY.git") {
		t.Fatal("secure")
	}
	inst, insp := PlanInsecureCloneWarnings("http://example.invalid/TESTONLY.git")
	if inst != InsecureCloneInstallWarning() || len(insp) != 1 || insp[0] != InsecureCloneInspectWarning() {
		t.Fatalf("%q %#v", inst, insp)
	}
	if !strings.Contains(inst, "insecure/local URL scheme") {
		t.Fatal("install text")
	}
	if !strings.Contains(insp[0], "insecure or local scheme") {
		t.Fatal("inspect text")
	}
	inst, insp = PlanInsecureCloneWarnings("https://example.invalid/TESTONLY.git")
	if inst != "" || insp != nil {
		t.Fatal("https clean")
	}
	prog := CloneProgressLine("https://example.invalid/TESTONLY.git", "plugins/x")
	if prog != "Cloning https://example.invalid/TESTONLY.git (subdir: plugins/x)..." {
		t.Fatalf("%q", prog)
	}
	if CloneProgressLine("https://example.invalid/TESTONLY.git", "") != "Cloning https://example.invalid/TESTONLY.git..." {
		t.Fatal("no subdir")
	}
}

func TestPlanOfferSettingsAfterInstall(t *testing.T) {
	if OfferSettingsChangePointer("TESTONLY-p") != "Change its settings any time: hermes plugins config TESTONLY-p" {
		t.Fatal("change pointer")
	}
	if OfferSettingsDeclinePointer("TESTONLY-p") != "Change them any time: hermes plugins config TESTONLY-p" {
		t.Fatal("decline")
	}
	if OfferSettingsHeader("TESTONLY-p") != "TESTONLY-p settings:" {
		t.Fatal("header")
	}
	if OfferSettingsStillNeeded([]string{"a", "b"}) != "Still needed: a, b" {
		t.Fatal("needed")
	}
	if OfferSettingsEditPrompt(true) != "Edit these now? [Y/n]: " || OfferSettingsEditPrompt(false) != "Edit these now? [y/N]: " {
		t.Fatal("prompt")
	}

	none := PlanOfferSettingsAfterInstall("TESTONLY-p", false, true, true, false, false, true)
	if none.Outcome != OfferSettingsNoSchema {
		t.Fatalf("no dir: %+v", none)
	}
	none = PlanOfferSettingsAfterInstall("TESTONLY-p", true, false, true, false, false, true)
	if none.Outcome != OfferSettingsNoSchema {
		t.Fatalf("no schema: %+v", none)
	}
	ptr := PlanOfferSettingsAfterInstall("TESTONLY-p", true, true, true, true, false, true)
	if ptr.Outcome != OfferSettingsPointer || ptr.Line != OfferSettingsChangePointer("TESTONLY-p") {
		t.Fatalf("brief: %+v", ptr)
	}
	ptr = PlanOfferSettingsAfterInstall("TESTONLY-p", true, true, true, false, true, true)
	if ptr.Outcome != OfferSettingsPointer {
		t.Fatalf("noninteractive: %+v", ptr)
	}
	ptr = PlanOfferSettingsAfterInstall("TESTONLY-p", true, true, true, false, false, false)
	if ptr.Outcome != OfferSettingsPointer {
		t.Fatalf("no tty: %+v", ptr)
	}
	offer := PlanOfferSettingsAfterInstall("TESTONLY-p", true, true, true, false, false, true)
	if offer.Outcome != OfferSettingsWouldOffer {
		t.Fatalf("would offer: %+v", offer)
	}

	edit, decline := PlanOfferSettingsAnswer("y", false, false)
	if !edit || decline {
		t.Fatal("y")
	}
	edit, decline = PlanOfferSettingsAnswer("", false, true)
	if !edit || decline {
		t.Fatal("missing default yes")
	}
	edit, decline = PlanOfferSettingsAnswer("", false, false)
	if edit || !decline {
		t.Fatal("default no")
	}
	edit, decline = PlanOfferSettingsAnswer("", true, true)
	if edit || !decline {
		t.Fatal("interrupt")
	}
}
