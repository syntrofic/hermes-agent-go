package cli

import (
	"strings"
	"testing"
)

func TestPluginsCapabilitiesEmptyLists(t *testing.T) {
	oneshotHome(t)
	code, so, se := run("plugins", "capabilities")
	if code != 0 || se != "" || !strings.Contains(so, "No plugins declare or hold capabilities.") {
		t.Fatalf("exit %d stdout=%q stderr=%q", code, so, se)
	}
	code, so, se = run("plugins", "capabilities", "testonly-x")
	if code != 1 || !strings.Contains(so+se, "No plugin named 'testonly-x'") {
		t.Fatalf("named exit %d stdout=%q stderr=%q", code, so, se)
	}
}

func TestPluginsCapabilitiesHelpStillWorks(t *testing.T) {
	oneshotHome(t)
	code, so, se := run("plugins", "capabilities", "--help")
	if code != 0 {
		t.Fatalf("help exit %d stderr=%q", code, se)
	}
	out := so + se
	if !strings.Contains(out, "capabilities") {
		t.Fatalf("help %q", out)
	}
}
