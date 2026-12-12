package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBackupCLIRoundTrip(t *testing.T) {
	src := oneshotHome(t)
	file := filepath.Join(t.TempDir(), "sample")
	cfg := filepath.Join(src, "config.yaml")
	if code, out, se := run("backup", "-o", file); code != 0 || !strings.Contains(out, "Backup complete: "+file+".zip") || se != "" {
		t.Fatalf("backup %d %q %q", code, out, se)
	}
	if err := os.WriteFile(cfg, []byte("model: new\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if code, out, se := run("import", file+".zip", "-f"); code != 0 || !strings.Contains(out, "Done. Your Hermes configuration has been restored.") || se != "" {
		t.Fatalf("restore %d %q %q", code, out, se)
	}
	if data, e := os.ReadFile(cfg); e != nil || string(data) != "model: mock-model\n" {
		t.Fatalf("restored %q, %v", data, e)
	}
	if code, out, se := run("backup", "-q", "--label", "trial"); code != 0 || !strings.Contains(out, "-trial\n") || se != "" {
		t.Fatalf("quick %d %q %q", code, out, se)
	}
	if code, out, se := run("backup", "-k", "-1"); code != 2 || !strings.Contains(se, "must be a non-negative integer") || out != "" {
		t.Fatalf("bad keep %d %q %q", code, out, se)
	}
	if code, out, se := run("import", file+".missing"); code != 1 || !strings.Contains(out, "Error: File not found:") || se != "" {
		t.Fatalf("missing %d %q %q", code, out, se)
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
