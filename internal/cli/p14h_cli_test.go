package cli

import (
	"strings"
	"testing"
)

func TestPluginsCapabilitiesVariantsBehave(t *testing.T) {
	oneshotHome(t)
	code, so, se := run("plugins", "capabilities")
	if code != 0 || !strings.Contains(so, "No plugins declare or hold capabilities.") {
		t.Fatalf("list exit %d stdout=%q stderr=%q", code, so, se)
	}
	code, so, se = run("plugins", "capabilities", "testonly-x")
	if code != 1 || !strings.Contains(so+se, "No plugin named 'testonly-x'") {
		t.Fatalf("named exit %d stdout=%q stderr=%q", code, so, se)
	}
	// --grant/--revoke are not official flags → argparse refuse (exit 2).
	for _, args := range [][]string{
		{"plugins", "capabilities", "testonly-x", "--grant"},
		{"plugins", "capabilities", "testonly-x", "--revoke"},
	} {
		code, so, se = run(args...)
		if code == 2 && (strings.Contains(se, "unrecognized") || strings.Contains(se, "usage") ||
			strings.Contains(se, "error:") || strings.Contains(se, "invalid")) {
			continue
		}
		t.Fatalf("%v exit %d stdout=%q stderr=%q", args, code, so, se)
	}
}
