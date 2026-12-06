package cli

import (
	"strings"
	"testing"
)

func TestPluginsCapabilitiesVariantsStayRefused(t *testing.T) {
	oneshotHome(t)
	for _, args := range [][]string{
		{"plugins", "capabilities"},
		{"plugins", "capabilities", "testonly-x"},
		{"plugins", "capabilities", "testonly-x", "--grant"},
		{"plugins", "capabilities", "testonly-x", "--revoke"},
	} {
		code, so, se := run(args...)
		if code == 70 {
			if so != "" || !strings.Contains(se, "not implemented yet in hermes-agent-go") {
				t.Fatalf("%v exit70 bad stderr=%q", args, se)
			}
			continue
		}
		if code == 2 && (strings.Contains(se, "unrecognized") || strings.Contains(se, "usage") ||
			strings.Contains(se, "is not a `hermes plugins` command.") || strings.Contains(se, "error:")) {
			continue
		}
		t.Fatalf("%v exit %d stdout=%q stderr=%q", args, code, so, se)
	}
}
