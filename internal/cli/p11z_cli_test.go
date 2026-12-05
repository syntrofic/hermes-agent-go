package cli

import (
	"path/filepath"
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

func TestPluginsValidateMissingPathIsFailNot70(t *testing.T) {
	// P12a: validate is static-only; a missing path fails admission (exit 1), not exit 70.
	oneshotHome(t)
	code, so, se := run("plugins", "validate", filepath.Join(t.TempDir(), "TESTONLY-missing"))
	if code == 70 {
		t.Fatalf("validate must not stay exit 70 after P12a: stderr=%q", se)
	}
	if code != 1 {
		t.Fatalf("missing plugin dir exit %d stdout=%q stderr=%q", code, so, se)
	}
	if !strings.Contains(so, "Validation failed.") && !strings.Contains(so, "is not a directory") {
		t.Fatalf("stdout %q", so)
	}
}
