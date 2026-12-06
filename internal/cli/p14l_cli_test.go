package cli

import (
	"strings"
	"testing"
)

func TestPluginsToggleAndUpdateAllStayExit70(t *testing.T) {
	oneshotHome(t)
	for _, args := range [][]string{
		{"plugins"}, // interactive toggle
		{"plugins", "update"},
		{"plugins", "auto-update", "on"},
		{"plugins", "auto-update", "off"},
		{"plugins", "config", "testonly-x"},
	} {
		code, so, se := run(args...)
		if code == 70 {
			if so != "" || !strings.Contains(se, "not implemented yet in hermes-agent-go") {
				t.Fatalf("%v exit70 bad stderr=%q", args, se)
			}
			continue
		}
		if code == 2 && (strings.Contains(se, "is not a `hermes plugins` command.") ||
			strings.Contains(se, "unrecognized arguments") ||
			strings.Contains(se, "invalid choice")) {
			continue
		}
		t.Fatalf("%v exit %d stdout=%q stderr=%q", args, code, so, se)
	}
}
