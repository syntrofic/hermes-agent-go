package plugins

import (
	"strings"
	"testing"
)

func TestCapabilityConsentTypography(t *testing.T) {
	if CapabilityConsentHeader("TESTONLY-p", "install") !=
		"Plugin TESTONLY-p requests the following capabilities:" {
		t.Fatal("install header")
	}
	if CapabilityConsentHeader("TESTONLY-p", "update") !=
		"Plugin TESTONLY-p now requests the following capabilities:" {
		t.Fatal("update header")
	}
	bullet := CapabilityConsentBullet("tools.override")
	if !strings.HasPrefix(bullet, "  tools.override — ") || CapabilityDescription("tools.override") == "" {
		t.Fatalf("bullet missing description")
	}
	if !strings.Contains(CapabilityConsentTrustNote(), "consent, not a sandbox") {
		t.Fatal("trust note")
	}
	ni := CapabilityConsentNonInteractiveRefuse("TESTONLY-p")
	if !strings.Contains(ni, "capabilities NOT granted") ||
		!strings.Contains(ni, "`hermes plugins capabilities TESTONLY-p`") {
		t.Fatalf("%q", ni)
	}
	if CapabilityConsentGrantPrompt() != "  Grant these capabilities? [y/N] " {
		t.Fatal("prompt")
	}
	granted := CapabilityConsentGrantedLine("TESTONLY-p", []string{"tools.override", "llm.model_override"})
	if !strings.Contains(granted, "✓ Granted: tools.override, llm.model_override") ||
		!strings.Contains(granted, "plugins.entries.TESTONLY-p.granted_capabilities") {
		t.Fatalf("%q", granted)
	}
	if !strings.Contains(CapabilityConsentDeclinedLine("TESTONLY-p"), "stays enabled") {
		t.Fatal("declined")
	}
}

func TestPlanCapabilityConsent(t *testing.T) {
	none := PlanCapabilityConsent("TESTONLY-p", "install", nil, false, false)
	if !none.Outcome || none.Kind != CapabilityConsentNothingPending {
		t.Fatalf("%+v", none)
	}
	needTTY := PlanCapabilityConsent("TESTONLY-p", "install", []string{"tools.override"}, false, true)
	if needTTY.Outcome || needTTY.Kind != CapabilityConsentNeedsTTY {
		t.Fatalf("%+v", needTTY)
	}
	if needTTY.Lines[0] != CapabilityConsentHeader("TESTONLY-p", "install") {
		t.Fatal("header line")
	}
	ok := PlanCapabilityConsent("TESTONLY-p", "enable", []string{"tools.override"}, true, true)
	if !ok.Outcome || ok.Kind != CapabilityConsentGranted {
		t.Fatalf("%+v", ok)
	}
	dec := PlanCapabilityConsent("TESTONLY-p", "enable", []string{"tools.override"}, true, false)
	if dec.Outcome || dec.Kind != CapabilityConsentDeclined {
		t.Fatalf("%+v", dec)
	}
}

func TestCapabilitiesListAndToolOverrideTypography(t *testing.T) {
	if CapabilitiesListNoneMessage() != "No plugins declare or hold capabilities." {
		t.Fatal("none")
	}
	if CapabilitiesPluginHeader("TESTONLY-p", "user") != "TESTONLY-p (user)" {
		t.Fatal("header")
	}
	if CapabilitiesDeclaredNoneLine() != "  declared: (none)" {
		t.Fatal("declared none")
	}
	if CapabilityStatusMark("tools.override", false, false) != CapabilityMarkNotGranted {
		t.Fatal("not granted")
	}
	if CapabilityStatusMark("tools.override", true, true) != CapabilityMarkGranted {
		t.Fatal("granted")
	}
	if CapabilityStatusMark("tools.override", true, false) != CapabilityMarkGrantedLegacy {
		t.Fatal("legacy")
	}
	if CapabilityDeclaredStatusLine("tools.override", false, false) != "  tools.override: not granted" {
		t.Fatal("status line")
	}
	if CapabilityUndeclaredGrantedLine("tools.override") !=
		"  tools.override: granted (not declared in manifest)" {
		t.Fatal("undeclared")
	}
	if !strings.Contains(ToolOverrideGrantPrompt(), "replace built-in tools") {
		t.Fatal("override prompt")
	}
	if PlanToolOverrideGrant("TESTONLY-p", true) != ToolOverrideGrantedLine("TESTONLY-p") {
		t.Fatal("grant")
	}
	if PlanToolOverrideGrant("TESTONLY-p", false) != ToolOverrideDeniedLine("TESTONLY-p") {
		t.Fatal("deny")
	}
}

func TestScrubGitURLAndCanonicalSource(t *testing.T) {
	// Obvious fake userinfo only — assert scrubbed form has no credentials.
	raw := "https://TESTONLY-user:TESTONLY-pass@example.invalid/TESTONLY/repo.git?token=TESTONLY#frag"
	got := ScrubGitURL(raw)
	if strings.Contains(got, "TESTONLY-user") || strings.Contains(got, "TESTONLY-pass") ||
		strings.Contains(got, "token=") || strings.Contains(got, "#frag") {
		t.Fatal("scrub must drop userinfo/query/fragment")
	}
	if got != "https://example.invalid/TESTONLY/repo.git" {
		t.Fatalf("scrubbed host/path: %q", got)
	}
	if ScrubGitURL("git@example.invalid:TESTONLY/repo.git") != "git@example.invalid:TESTONLY/repo.git" {
		t.Fatal("non-http unchanged")
	}
	v6 := ScrubGitURL("https://TESTONLY-user@[2001:db8::1]:8443/TESTONLY.git")
	if strings.Contains(v6, "TESTONLY-user") {
		t.Fatal("v6 userinfo scrub")
	}
	if !strings.Contains(v6, "[2001:db8::1]:8443") || !strings.HasSuffix(v6, "/TESTONLY.git") {
		t.Fatalf("v6 host: %q", v6)
	}
	canon := CanonicalSource("https://TESTONLY-user@example.invalid/TESTONLY.git", "plugins/x")
	if strings.Contains(canon, "TESTONLY-user") || !strings.HasSuffix(canon, "#plugins/x") {
		t.Fatalf("canonical: %q", canon)
	}
	if CouldNotSanitizeInstalledGitRemotePrefix() != "Could not sanitize installed Git remote:\n" {
		t.Fatal("prefix")
	}
}
