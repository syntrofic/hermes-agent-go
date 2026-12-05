package cli

import (
	"strings"
	"testing"
)

func TestPluginsIdleTasksVariantsStayExit70(t *testing.T) {
	oneshotHome(t)
	for _, args := range [][]string{
		{"plugins", "idle-tasks"},
		{"plugins", "idle-tasks", "testonly-p"},
		{"plugins", "idle-tasks", "--pause", "testonly-task"},
		{"plugins", "idle-tasks", "testonly-p", "--resume", "testonly-task"},
	} {
		code, so, se := run(args...)
		if code != 70 || so != "" || !strings.Contains(se, "not implemented yet in hermes-agent-go") {
			t.Fatalf("%v exit %d stdout=%q stderr=%q", args, code, so, se)
		}
	}
}
