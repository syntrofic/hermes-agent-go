package cli

import (
	"strings"
	"testing"
)

func TestSkillsInspectSnapshotAndMCPRemoveStayExit70(t *testing.T) {
	oneshotHome(t)
	for _, args := range [][]string{
		{"skills", "inspect", "TESTONLY"},
		{"skills", "snapshot"},
		{"skills", "tap"},
		{"skills", "config"},
		{"skills", "diff", "TESTONLY"},
		{"skills", "repair-official", "TESTONLY-skill", "--yes"},
		{"mcp", "remove", "TESTONLY-server"},
	} {
		code, so, se := run(args...)
		if code == 70 {
			if so != "" || !strings.Contains(se, "not implemented yet in hermes-agent-go") {
				t.Fatalf("%v exit70 bad stderr=%q stdout=%q", args, se, so)
			}
			continue
		}
		if code == 2 && (strings.Contains(se, "unrecognized arguments") ||
			strings.Contains(se, "the following arguments are required") ||
			strings.Contains(se, "invalid choice") ||
			strings.Contains(se, "usage:") ||
			strings.Contains(se, "error:")) {
			continue
		}
		t.Fatalf("%v exit %d stdout=%q stderr=%q", args, code, so, se)
	}
}
