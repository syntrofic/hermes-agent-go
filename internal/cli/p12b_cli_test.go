package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPluginsValidatePrivateImportWarnCLI(t *testing.T) {
	oneshotHome(t)
	dir := filepath.Join(t.TempDir(), "testonly-priv")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(
		"name: testonly-priv\nversion: \"1\"\ndescription: TESTONLY\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "__init__.py"), []byte(
		"from hermes_cli.cli_config_load import _parse_service_tier_config\n\ndef register(ctx):\n    pass\n"), 0o644)
	code, so, se := run("plugins", "validate", dir)
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	if !strings.Contains(so, "Validation passed.") {
		t.Fatalf("%q", so)
	}
	if !strings.Contains(so, "private core imports") {
		t.Fatalf("warn missing: %q", so)
	}
}

func TestPluginsValidateSymlinkEscapeFailsCLI(t *testing.T) {
	oneshotHome(t)
	dir := filepath.Join(t.TempDir(), "testonly-esc")
	_ = os.MkdirAll(dir, 0o755)
	outside := t.TempDir()
	_ = os.WriteFile(filepath.Join(outside, "x.txt"), []byte("TESTONLY"), 0o644)
	if err := os.Symlink(filepath.Join(outside, "x.txt"), filepath.Join(dir, "escape.txt")); err != nil {
		t.Skip(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(
		"name: testonly-esc\nversion: \"1\"\ndescription: x\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "__init__.py"), []byte("def register(ctx):\n    pass\n"), 0o644)
	code, so, se := run("plugins", "validate", dir)
	if code != 1 {
		t.Fatalf("exit %d stdout=%q stderr=%q", code, so, se)
	}
	if !strings.Contains(so, "Validation failed.") || !strings.Contains(so, "security scan") {
		t.Fatalf("%q", so)
	}
	if strings.Contains(so, outside) {
		t.Fatalf("must not echo outside path")
	}
}
