package cli

import (
	"strings"
	"testing"
)

func TestHooksMutatorsStayExit70(t *testing.T) {
	oneshotHome(t)
	for _, args := range [][]string{
		{"hooks"},
		{"hooks", "list"},
		{"hooks", "doctor"},
		{"hooks", "test", "pre_tool_call"},
		{"hooks", "revoke", "TESTONLY-cmd.sh"},
	} {
		code, so, se := run(args...)
		if code == 70 {
			if so != "" || !strings.Contains(se, "not implemented yet in hermes-agent-go") {
				t.Fatalf("%v exit70 bad stderr=%q stdout=%q", args, se, so)
			}
			continue
		}
		if code == 2 && (strings.Contains(se, "the following arguments are required") ||
			strings.Contains(se, "unrecognized arguments") ||
			strings.Contains(se, "invalid choice")) {
			continue
		}
		t.Fatalf("%v exit %d stdout=%q stderr=%q", args, code, so, se)
	}
}
