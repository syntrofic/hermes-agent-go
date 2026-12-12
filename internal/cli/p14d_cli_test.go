package cli

import (
	"strings"
	"testing"
)

func TestPluginsIdleTasksVariantsBehave(t *testing.T) {
	oneshotHome(t)
	code, so, se := run("plugins", "idle-tasks")
	if code != 0 || !strings.Contains(so, "No plugin idle tasks have been seeded") {
		t.Fatalf("list exit %d stdout=%q stderr=%q", code, so, se)
	}
	code, so, se = run("plugins", "idle-tasks", "testonly-p")
	if code != 0 || !strings.Contains(so, "No plugin idle tasks have been seeded") {
		t.Fatalf("named empty exit %d stdout=%q stderr=%q", code, so, se)
	}
	code, so, se = run("plugins", "idle-tasks", "--pause", "testonly-task")
	if code != 1 || !strings.Contains(se, "name the plugin to pause or resume") {
		t.Fatalf("pause needs plugin exit %d stdout=%q stderr=%q", code, so, se)
	}
	code, so, se = run("plugins", "idle-tasks", "testonly-p", "--resume", "testonly-task")
	if code != 1 || !strings.Contains(se, "No idle task") {
		t.Fatalf("resume missing exit %d stdout=%q stderr=%q", code, so, se)
	}
}
