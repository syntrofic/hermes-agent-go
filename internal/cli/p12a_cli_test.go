package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPluginsValidatePassAndFailCLI(t *testing.T) {
	oneshotHome(t)
	dir := filepath.Join(t.TempDir(), "testonly-v")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "name: testonly-v\nversion: \"1.2.3\"\ndescription: TESTONLY validate\n"
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "__init__.py"), []byte("# TESTONLY\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	code, so, se := run("plugins", "validate", dir)
	if code != 0 || se != "" {
		t.Fatalf("pass exit %d stderr=%q stdout=%q", code, se, so)
	}
	if !strings.Contains(so, "Validation passed.") || !strings.Contains(so, "✓ manifest") {
		t.Fatalf("stdout %q", so)
	}

	code, so, se = run("plugins", "validate", dir, "--json")
	if code != 0 || se != "" {
		t.Fatalf("json exit %d stderr=%q", code, se)
	}
	var env map[string]any
	if err := json.Unmarshal([]byte(so), &env); err != nil {
		t.Fatal(err)
	}
	if env["ok"] != true {
		t.Fatalf("%v", env)
	}

	// missing fields → exit 1
	bad := filepath.Join(t.TempDir(), "testonly-bad")
	_ = os.MkdirAll(bad, 0o755)
	_ = os.WriteFile(filepath.Join(bad, "plugin.yaml"), []byte("name: testonly-bad\n"), 0o644)
	code, so, se = run("plugins", "validate", bad)
	if code != 1 {
		t.Fatalf("fail exit %d stdout=%q stderr=%q", code, so, se)
	}
	if !strings.Contains(so, "Validation failed.") {
		t.Fatalf("%q", so)
	}
}

func TestPluginsValidateInstallDepsStaysExit70(t *testing.T) {
	oneshotHome(t)
	dir := filepath.Join(t.TempDir(), "testonly-deps")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(
		"name: testonly-deps\nversion: \"1\"\ndescription: x\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "__init__.py"), []byte(""), 0o644)
	code, so, se := run("plugins", "validate", dir, "--install-deps")
	if code != 70 || so != "" || !strings.Contains(se, "not implemented yet in hermes-agent-go") {
		t.Fatalf("install-deps exit %d stdout=%q stderr=%q", code, so, se)
	}
}

func TestPluginsValidateHelpStillWorks(t *testing.T) {
	oneshotHome(t)
	code, so, se := run("plugins", "validate", "--help")
	if code != 0 {
		t.Fatalf("help exit %d stderr=%q", code, se)
	}
	out := so + se
	if !strings.Contains(out, "validate") || !strings.Contains(out, "--json") {
		t.Fatalf("help %q", out)
	}
}
