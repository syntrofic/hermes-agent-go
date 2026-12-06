package plugins

import (
	"strings"
	"testing"
)

func TestSlashPluginsNoneInstalledLines(t *testing.T) {
	got := SlashPluginsNoneInstalledLines("$HERMES_HOME", 0)
	want := []string{
		"No user plugins installed.",
		"  Install one: hermes plugins install owner/repo",
		"  Or drop a plugin directory into $HERMES_HOME/plugins/",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("%q", got)
	}
	got = SlashPluginsNoneInstalledLines("~/.hermes/", 3)
	if !strings.Contains(got[2], "~/.hermes/plugins/") {
		t.Fatalf("%q", got[2])
	}
	if got[3] != "  (3 bundled plugins available — see: hermes plugins list)" {
		t.Fatalf("%q", got[3])
	}
}

func TestFormatSlashPluginsListRows(t *testing.T) {
	rows := []SlashPluginRow{
		{Name: "testonly-b", Version: "1.0", Status: "disabled", Tools: 2},
		{Name: "testonly-a", Status: "enabled", Hooks: 1, Commands: 3},
		{Name: "testonly-c", Status: "not enabled", Error: "TESTONLY load failed"},
	}
	got := FormatSlashPluginsList(rows, 5, "$HERMES_HOME")
	if got[0] != "User plugins (3):" {
		t.Fatalf("%q", got[0])
	}
	// sorted by name
	if !strings.HasPrefix(got[1], "  ✓ testonly-a") || !strings.Contains(got[1], "(1 hooks, 3 commands)") {
		t.Fatalf("%q", got[1])
	}
	if !strings.HasPrefix(got[2], "  ✗ testonly-b v1.0 [disabled]") || !strings.Contains(got[2], "(2 tools)") {
		t.Fatalf("%q", got[2])
	}
	if !strings.HasPrefix(got[3], "  ○ testonly-c [not enabled]") || !strings.Contains(got[3], "— TESTONLY load failed") {
		t.Fatalf("%q", got[3])
	}
	if got[4] != SlashPluginsBundledMore(5) {
		t.Fatalf("%q", got[4])
	}
	if got[5] != SlashPluginsEnableDisableHint() {
		t.Fatalf("%q", got[5])
	}
}

func TestFilterUserSlashPluginRows(t *testing.T) {
	user, n := FilterUserSlashPluginRows([]SlashPluginRow{
		{Name: "u", Source: "user"},
		{Name: "b", Source: "bundled"},
		{Name: "g", Source: "git"},
	})
	if n != 1 || len(user) != 2 || user[0].Name != "u" {
		t.Fatalf("%v %d", user, n)
	}
}

func TestSlashPluginsRoute(t *testing.T) {
	lines, mut := SlashPluginsRoute(nil, nil, 0, "$HERMES_HOME", false, 24)
	if mut || lines[0] != "No user plugins installed." {
		t.Fatalf("%v %v", lines, mut)
	}
	_, mut = SlashPluginsRoute([]string{"update"}, nil, 0, "$HERMES_HOME", false, 24)
	if !mut {
		t.Fatal("update mutates")
	}
	lines, mut = SlashPluginsRoute([]string{"auto-update"}, nil, 0, "$HERMES_HOME", true, 24)
	if mut || !strings.Contains(lines[0], "Plugin auto-update: on") {
		t.Fatalf("%v", lines)
	}
	if SlashPluginsSystemError("TESTONLY boom") != "Plugin system error: TESTONLY boom" {
		t.Fatal("syserr")
	}
}
