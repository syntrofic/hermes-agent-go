package plugins

import (
	"strings"
	"testing"
)

func TestLegacyRelayRefuseAndKeys(t *testing.T) {
	if !IsLegacyRelayPluginKey("nemo_relay") || !IsLegacyRelayPluginKey("observability/nemo_relay") {
		t.Fatal("legacy keys")
	}
	if IsLegacyRelayPluginKey("TESTONLY-other") {
		t.Fatal("non-legacy")
	}
	got := LegacyRelayPluginKeysFromValues([]string{
		"TESTONLY-x", "nemo_relay", "observability/nemo_relay", "nemo_relay",
	})
	if len(got) != 2 || got[0] != "nemo_relay" || got[1] != "observability/nemo_relay" {
		t.Fatalf("%#v", got)
	}
	msg := LegacyRelayRemovedRefuse("nemo_relay")
	if !strings.Contains(msg, "was removed") || !strings.Contains(msg, RelayPluginsConfigEnv) {
		t.Fatalf("%q", msg)
	}
	if RelayPluginsConfigEnv != "HERMES_NEMO_RELAY_PLUGINS_TOML" {
		t.Fatal("env name")
	}
	names := LegacyRelayExportEnvVarNames()
	if len(names) != 12 {
		t.Fatalf("count: %d", len(names))
	}
	// assert key names only — never echo values
	for _, n := range names {
		if !strings.HasPrefix(n, "HERMES_NEMO_RELAY_") {
			t.Fatalf("unexpected key name shape: %q", n)
		}
	}
	present := map[string]bool{
		"HERMES_NEMO_RELAY_ATOF_ENABLED": true,
		"HERMES_NEMO_RELAY_ATIF_ENABLED": true,
		"HERMES_NEMO_RELAY_ATOF_MODE":    false, // treated as empty / absent
	}
	cfg := ConfiguredLegacyRelayEnvVarNames(present)
	if len(cfg) != 2 || cfg[0] != "HERMES_NEMO_RELAY_ATIF_ENABLED" || cfg[1] != "HERMES_NEMO_RELAY_ATOF_ENABLED" {
		t.Fatalf("%#v", cfg)
	}
}

func TestEnableDisableConsoleTypography(t *testing.T) {
	if PluginEnabledLine("TESTONLY-p") != "✓ Plugin TESTONLY-p enabled." {
		t.Fatal("enabled")
	}
	if PluginAlreadyEnabledLine("TESTONLY-p") != "Plugin 'TESTONLY-p' is already enabled." {
		t.Fatal("already enabled")
	}
	if PluginDisabledLine("TESTONLY-p") != "⊘ Plugin TESTONLY-p disabled." {
		t.Fatal("disabled")
	}
	if PluginAlreadyDisabledLine("TESTONLY-p") != "Plugin 'TESTONLY-p' is already disabled." {
		t.Fatal("already disabled")
	}

	ch, line := PlanEnableConsoleOutcome("TESTONLY-p", false)
	if !ch || line != PluginEnabledLine("TESTONLY-p") {
		t.Fatalf("enable change: %v %q", ch, line)
	}
	ch, line = PlanEnableConsoleOutcome("TESTONLY-p", true)
	if ch || line != PluginAlreadyEnabledLine("TESTONLY-p") {
		t.Fatalf("enable noop: %v %q", ch, line)
	}

	ch, line = PlanDisableConsoleOutcome("TESTONLY-p", false)
	if !ch || line != PluginDisabledLine("TESTONLY-p") {
		t.Fatalf("disable change: %v %q", ch, line)
	}
	hint := GatewayReloadHint(nil, "TESTONLY-p")
	if !strings.Contains(hint, "hermes gateway restart") {
		t.Fatalf("hint: %q", hint)
	}
	ch, line = PlanDisableConsoleOutcome("TESTONLY-p", true)
	if ch || line != PluginAlreadyDisabledLine("TESTONLY-p") {
		t.Fatalf("disable noop: %v %q", ch, line)
	}
}

func TestRemoveCLIAndDashboardEnvelopes(t *testing.T) {
	if PluginRemovedCLILine("TESTONLY-p", "/TESTONLY/plugins") !=
		"✗ Plugin TESTONLY-p removed from /TESTONLY/plugins" {
		t.Fatal("removed line")
	}
	if !strings.Contains(MemoryProviderResetHint(), "memory.provider pointed at this plugin") ||
		!strings.Contains(MemoryProviderResetHint(), "`hermes memory setup`") {
		t.Fatal("memory hint")
	}
	lines := PlanRemoveCLILines("TESTONLY-p", "/TESTONLY/plugins", true)
	if len(lines) != 2 || lines[0] != PluginRemovedCLILine("TESTONLY-p", "/TESTONLY/plugins") ||
		lines[1] != MemoryProviderResetHint() {
		t.Fatalf("%#v", lines)
	}
	plain := PlanRemoveCLILines("TESTONLY-p", "/TESTONLY/plugins", false)
	if len(plain) != 1 {
		t.Fatalf("%#v", plain)
	}

	if DashboardRemoveBundledRefuse() != "Bundled plugins cannot be removed from the dashboard." {
		t.Fatal("bundled")
	}
	nf := DashboardRemoveNotFoundResult("TESTONLY-p", "/TESTONLY/plugins")
	if nf["ok"] != false || nf["error"] != "Plugin 'TESTONLY-p' was not found under /TESTONLY/plugins." {
		t.Fatalf("%#v", nf)
	}
	err := DashboardRemoveErrorResult("TESTONLY-p", "TESTONLY-os-err")
	if err["ok"] != false || err["error"] != "Could not remove plugin 'TESTONLY-p': TESTONLY-os-err" {
		t.Fatalf("%#v", err)
	}
	ok := DashboardRemoveOKResult("TESTONLY-p", false)
	if ok["ok"] != true || ok["name"] != "TESTONLY-p" {
		t.Fatalf("%#v", ok)
	}
	if _, has := ok["cleared_memory_provider"]; has {
		t.Fatal("cleared absent")
	}
	cleared := DashboardRemoveOKResult("TESTONLY-p", true)
	if cleared["cleared_memory_provider"] != true {
		t.Fatalf("%#v", cleared)
	}
}
