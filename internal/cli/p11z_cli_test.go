package cli

import (
	"strings"
	"testing"
)

func TestBackupCLICommandsStayExit70(t *testing.T) {
	oneshotHome(t)
	for _, args := range [][]string{
		{"backup"},
		{"import", "TESTONLY-archive.zip"},
	} {
		code, so, se := run(args...)
		if code != 70 || so != "" || !strings.Contains(se, "not implemented yet in hermes-agent-go") {
			t.Fatalf("%v exit %d stdout=%q stderr=%q", args, code, so, se)
		}
	}
}

func TestBackupHelpStillWorks(t *testing.T) {
	oneshotHome(t)
	code, so, se := run("backup", "--help")
	if code != 0 {
		t.Fatalf("backup --help exit %d stderr=%q stdout=%q", code, se, so)
	}
	out := so + se
	if !strings.Contains(out, "backup") {
		t.Fatalf("help output missing backup: %q", out)
	}
}

func TestPluginsValidateStillExit70(t *testing.T) {
	oneshotHome(t)
	code, so, se := run("plugins", "validate", "TESTONLY-plugin")
	if code != 70 || so != "" || !strings.Contains(se, "not implemented yet in hermes-agent-go") {
		t.Fatalf("validate exit %d stdout=%q stderr=%q", code, so, se)
	}
}
