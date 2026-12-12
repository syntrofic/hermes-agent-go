package cli

import (
	"strings"
	"testing"
)

// hermes_cli/main_agent_cmds.py invokes _require_tty for both paths.
func TestToolsRequiresTerminal(t *testing.T) {
	oneshotHome(t)
	old := runStdin
	runStdin = strings.NewReader("")
	t.Cleanup(func() { runStdin = old })
	for _, args := range [][]string{{"tools"}, {"tools", "--summary"}} {
		code, so, se := run(args...)
		const want = "Error: 'hermes tools' requires an interactive terminal.\nIt cannot be run through a pipe or non-interactive subprocess.\nRun it directly in your terminal instead.\n"
		if code != 1 || so != "" || se != want {
			t.Fatalf("%v exit %d stdout=%q stderr=%q", args, code, so, se)
		}
	}
}
