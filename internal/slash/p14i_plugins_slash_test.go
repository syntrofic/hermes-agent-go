package slash

import (
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestSlashPluginsListEmptyAndRows(t *testing.T) {
	env := &Env{CLI: true, HomeDisplay: "~/.hermes-fixture"}
	got := Dispatch("/plugins", env)
	if got.NotSlash || got.Exit {
		t.Fatalf("%+v", got)
	}
	if !strings.Contains(got.Output, "No user plugins installed.") {
		t.Fatalf("%q", got.Output)
	}
	if !strings.Contains(got.Output, "~/.hermes-fixture/plugins/") {
		t.Fatalf("%q", got.Output)
	}
	if strings.Contains(got.Output, "not implemented yet") {
		t.Fatalf("list should be implemented: %q", got.Output)
	}

	env.PluginRows = []plugins.SlashPluginRow{
		{Name: "testonly-z", Status: "enabled", Tools: 1},
		{Name: "testonly-a", Version: "2.0", Status: "disabled"},
	}
	env.BundledPluginCount = 2
	got = Dispatch("/plugins", env)
	if !strings.Contains(got.Output, "User plugins (2):") {
		t.Fatalf("%q", got.Output)
	}
	if !strings.Contains(got.Output, "✓ testonly-z") || !strings.Contains(got.Output, "✗ testonly-a v2.0 [disabled]") {
		t.Fatalf("%q", got.Output)
	}
	if !strings.Contains(got.Output, "(+2 bundled — see: hermes plugins list)") {
		t.Fatalf("%q", got.Output)
	}
}

func TestSlashPluginsUpdateAutoUpdateRuntimeAndStatus(t *testing.T) {
	env := &Env{CLI: true, HomeDisplay: "$HERMES_HOME", PluginAutoApply: true, PluginCheckHours: 24}
	env.SlashCommand = func(command, args string) Result {
		return Result{Output: "runtime " + args}
	}
	got := Dispatch("/plugins update", env)
	if got.Output != "runtime update" {
		t.Fatalf("%q", got.Output)
	}
	got = Dispatch("/plugins auto-update on", env)
	if got.Output != "runtime auto-update on" {
		t.Fatalf("%q", got.Output)
	}
	env.SlashCommand = nil
	got = Dispatch("/plugins auto-update", env)
	if !strings.Contains(got.Output, "Plugin auto-update: on (gateway check every 24h") {
		t.Fatalf("%q", got.Output)
	}
	got = Dispatch("/plugins update x", env)
	if !strings.Contains(got.Output, "Usage: /plugins update") {
		t.Fatalf("%q", got.Output)
	}
	got = Dispatch("/plugins weird", env)
	if !strings.Contains(got.Output, "Error: /plugins weird is not implemented yet") {
		t.Fatalf("%q", got.Output)
	}
}
