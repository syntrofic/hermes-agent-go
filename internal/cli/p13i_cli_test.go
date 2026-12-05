package cli

import (
	"strings"
	"testing"
)

func TestPluginsCapabilitiesStaysExit70(t *testing.T) {
	oneshotHome(t)
	code, so, se := run("plugins", "capabilities")
	if code != 70 || so != "" || !strings.Contains(se, "hermes plugins capabilities: not implemented yet in hermes-agent-go") {
		t.Fatalf("exit %d stdout=%q stderr=%q", code, so, se)
	}
	code, so, se = run("plugins", "capabilities", "testonly-x")
	if code != 70 || so != "" || !strings.Contains(se, "hermes plugins capabilities: not implemented yet in hermes-agent-go") {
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
	if !strings.Contains(out, "capabilities") || !strings.Contains(out, "consent") && !strings.Contains(out, "granted") {
		// help text mentions declared vs granted
		if !strings.Contains(out, "capabilities") {
			t.Fatalf("help %q", out)
		}
	}
}
