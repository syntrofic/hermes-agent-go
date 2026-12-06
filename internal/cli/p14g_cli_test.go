package cli

import (
	"strings"
	"testing"
)

func TestPluginsDoctorCIAndPackStayRefused(t *testing.T) {
	oneshotHome(t)
	// doctor --ci on default "." (empty cwd under oneshot) → error report, exit 1
	code, so, se := run("plugins", "doctor", "--ci")
	if code != 1 || !strings.Contains(so, "Plugin Doctor:") || !strings.Contains(so, "ERROR:") {
		t.Fatalf("doctor --ci exit %d stdout=%q stderr=%q", code, so, se)
	}
	code, so, se = run("plugins", "doctor", "testonly-x")
	if code != 0 || !strings.Contains(so, "was not found") {
		t.Fatalf("doctor unknown exit %d stdout=%q stderr=%q", code, so, se)
	}
	// pack may still be exit 70 on this branch
	for _, args := range [][]string{
		{"plugins", "pack"},
		{"plugins", "pack", "export"},
	} {
		code, so, se = run(args...)
		if code == 70 {
			if so != "" || !strings.Contains(se, "not implemented yet in hermes-agent-go") {
				t.Fatalf("%v exit70 bad stderr=%q", args, se)
			}
			continue
		}
		if code == 2 && (strings.Contains(se, "unrecognized") || strings.Contains(se, "usage") ||
			strings.Contains(se, "is not a `hermes plugins` command.") || strings.Contains(se, "error:") ||
			strings.Contains(se, "invalid choice")) {
			continue
		}
		// pack may already be implemented on a merged main later
		if code == 1 && strings.Contains(so+se, "Usage: hermes plugins pack") {
			continue
		}
		t.Fatalf("%v exit %d stdout=%q stderr=%q", args, code, so, se)
	}
}
