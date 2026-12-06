package plugins

import (
	"strings"
	"testing"
)

func TestPlanGetConfigAndHasPlugin(t *testing.T) {
	cfg := map[string]any{
		"plugins": map[string]any{
			"entries": map[string]any{
				"TESTONLY-id": map[string]any{
					"settings": map[string]any{"endpoint": "https://TESTONLY.example/"},
					"config":   map[string]any{"endpoint": "legacy", "retry": map[string]any{"policy": "legacy-r"}},
				},
			},
		},
	}
	v, warn, err := PlanGetConfig(cfg, "TESTONLY-id", "endpoint", "d")
	if warn != "" || err != "" || v != "https://TESTONLY.example/" {
		t.Fatalf("%v %q %q", v, warn, err)
	}
	v, _, _ = PlanGetConfig(cfg, "TESTONLY-id", "retry.policy", "d")
	if v != "legacy-r" {
		t.Fatalf("legacy fallback %v", v)
	}
	v, _, _ = PlanGetConfig(cfg, "TESTONLY-missing", "endpoint", "d")
	if v != "d" {
		t.Fatal("default")
	}
	v, warn, err = PlanGetConfig(cfg, "TESTONLY-id", "plugins.x", "d")
	if v != "d" || warn == "" || !strings.Contains(warn, "Rejected config path") || err == "" {
		t.Fatalf("%v %q %q", v, warn, err)
	}
	if RejectedConfigPathWarning(12, "TESTONLY-id") != "Rejected config path 12 from plugin TESTONLY-id" {
		t.Fatal("warn typography")
	}

	reg := map[string]LoadedPluginFixture{
		"TESTONLY-id": {Enabled: true, Name: "Nice"},
		"other":       {Enabled: false, Name: "Off"},
	}
	if !HasPluginEnabled(reg, "TESTONLY-id") || !HasPluginEnabled(reg, "Nice") {
		t.Fatal("match")
	}
	if HasPluginEnabled(reg, "Off") || HasPluginEnabled(reg, "missing") {
		t.Fatal("no match")
	}
}

func TestLocalePlatformSlackAdmitTypography(t *testing.T) {
	if NormalizeLanguageID(" Pt_BR ") != "pt-br" || NormalizeLanguageID(1) != "" {
		t.Fatal("normalize")
	}
	if !IsLanguageID("pl") || !IsLanguageID("zh-hant") || IsLanguageID("1") || IsLanguageID("") {
		t.Fatal("id")
	}
	id, ok, err := AdmitRegisterLocale("TESTONLY-plug", "pl", "core")
	if !ok || id != "pl" || err != "" {
		t.Fatalf("%q %v %q", id, ok, err)
	}
	_, ok, err = AdmitRegisterLocale("TESTONLY-plug", "nope!", "core")
	if ok || !strings.Contains(err, "invalid language id") {
		t.Fatalf("%v %q", ok, err)
	}
	_, ok, err = AdmitRegisterLocale("TESTONLY-plug", "pl", "web")
	if ok || !strings.Contains(err, "unknown surface") || !strings.Contains(err, "core, tui, desktop") {
		t.Fatalf("%v %q", ok, err)
	}
	skip := LocaleFileSkippedWarning("TESTONLY-plug", "TESTONLY-locales/pl.yaml", "boom")
	if skip != "Plugin 'TESTONLY-plug' locale file TESTONLY-locales/pl.yaml skipped: boom" {
		t.Fatalf("%q", skip)
	}

	if !CoreShipsPlatform("telegram") || CoreShipsPlatform("TESTONLY-custom") {
		t.Fatal("core ships")
	}
	if !ShouldRefuseTrustedInbound(true, false, "telegram") ||
		ShouldRefuseTrustedInbound(true, true, "telegram") ||
		ShouldRefuseTrustedInbound(false, false, "telegram") ||
		ShouldRefuseTrustedInbound(true, false, "TESTONLY-custom") {
		t.Fatal("trusted gate")
	}
	refuse := TrustedInboundRefuseError("TESTONLY-plug", "telegram")
	if !strings.Contains(refuse, "trusted_inbound") || !strings.Contains(refuse, "TESTONLY-plug") {
		t.Fatalf("%q", refuse)
	}

	ok, err = AdmitSlackActionHandler("TESTONLY-plug", "btn", true)
	if !ok || err != "" {
		t.Fatalf("%v %q", ok, err)
	}
	ok, err = AdmitSlackActionHandler("TESTONLY-plug", "btn", false)
	if ok || !strings.Contains(err, "non-callable callback") {
		t.Fatalf("%v %q", ok, err)
	}
	ok, err = AdmitSlackActionHandler("TESTONLY-plug", "  ", true)
	if ok || !strings.Contains(err, "empty action_id") {
		t.Fatalf("%v %q", ok, err)
	}
	ok, err = AdmitSlackActionHandler("TESTONLY-plug", nil, true)
	if ok || !strings.Contains(err, "empty action_id") {
		t.Fatalf("%v %q", ok, err)
	}

	key, ok, err := AdmitPlatformHandlerFactory("TESTONLY-plug", " Telegram ", true)
	if !ok || key != "telegram" || err != "" {
		t.Fatalf("%q %v %q", key, ok, err)
	}
	_, ok, err = AdmitPlatformHandlerFactory("TESTONLY-plug", "x", false)
	if ok || !strings.Contains(err, "non-callable factory") {
		t.Fatalf("%v %q", ok, err)
	}
	_, ok, err = AdmitPlatformHandlerFactory("TESTONLY-plug", "  ", true)
	if ok || !strings.Contains(err, "empty platform name") {
		t.Fatalf("%v %q", ok, err)
	}

	if !strings.Contains(RedactionPatternRegistrationFailedWarning("TESTONLY-plug", "bad"), "redaction pattern") {
		t.Fatal("redact")
	}
	if !strings.Contains(ContextReferenceRegistrationFailedWarning("TESTONLY-plug", "x"), "context reference") {
		t.Fatal("ctxref")
	}
	w := DashboardAuthRegistrationFailedWarning("TESTONLY-plug", "auth", "boom")
	if !strings.Contains(w, "dashboard-auth provider 'auth'") || !strings.Contains(w, "boom") {
		t.Fatalf("%q", w)
	}
}
