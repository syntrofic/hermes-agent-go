package plugins_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestPrivateImportFindingsWarn(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "testonly-priv")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "name: testonly-priv\nversion: \"1\"\ndescription: x\n"
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	// Private Hermes import (not on public API).
	init := "from tools.tirith_security import something\n\ndef register(ctx):\n    pass\n"
	if err := os.WriteFile(filepath.Join(dir, "__init__.py"), []byte(init), 0o644); err != nil {
		t.Fatal(err)
	}
	hits := plugins.PrivateImportFindings(dir)
	if len(hits) == 0 {
		t.Fatal("expected private import finding")
	}
	joined := strings.Join(hits, "; ")
	if !strings.Contains(joined, "tools.tirith_security") {
		t.Fatalf("hits %v", hits)
	}

	rep := plugins.ValidatePluginDir(dir)
	if !rep.OK() {
		// loadable+manifest should pass; private imports are warnings only
		t.Fatalf("private imports must warn not fail: %s", plugins.FormatValidate(rep))
	}
	warn := strings.Join(rep.Warnings, "\n")
	if !strings.Contains(warn, "private core imports") {
		t.Fatalf("warn missing: %q", warn)
	}
	if strings.Contains(warn, "password") || strings.Contains(warn, "sk-") {
		t.Fatalf("must not leak secrets")
	}
}

func TestPrivateImportPublicAPIAllowed(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "testonly-pub")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(
		"name: testonly-pub\nversion: \"1\"\ndescription: x\n"), 0o644)
	// agent.redact:redact_sensitive_text is on public API as module:Name — importing module alone
	// may still flag if module not listed. Use a module entry if present.
	init := "from agent.redact import redact_sensitive_text\n\ndef register(ctx):\n    pass\n"
	_ = os.WriteFile(filepath.Join(dir, "__init__.py"), []byte(init), 0o644)
	hits := plugins.PrivateImportFindings(dir)
	for _, h := range hits {
		if strings.Contains(h, "redact_sensitive_text") {
			t.Fatalf("public API import flagged: %v", hits)
		}
	}
}

func TestPrivateImportTYPECheckingSkipped(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "testonly-tc")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(
		"name: testonly-tc\nversion: \"1\"\ndescription: x\n"), 0o644)
	init := "from typing import TYPE_CHECKING\nif TYPE_CHECKING:\n    from tools.tirith_security import x\n\ndef register(ctx):\n    pass\n"
	_ = os.WriteFile(filepath.Join(dir, "__init__.py"), []byte(init), 0o644)
	hits := plugins.PrivateImportFindings(dir)
	if len(hits) != 0 {
		t.Fatalf("TYPE_CHECKING must be skipped: %v", hits)
	}
}

func TestSecurityScanSymlinkEscapeDangerous(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "testonly-esc")
	_ = os.MkdirAll(dir, 0o755)
	outside := t.TempDir()
	_ = os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("TESTONLY-no-secret"), 0o644)
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(dir, "escape.txt")); err != nil {
		t.Skip(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(
		"name: testonly-esc\nversion: \"1\"\ndescription: x\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "__init__.py"), []byte("def register(ctx):\n    pass\n"), 0o644)

	res := plugins.ScanPluginStructure(dir)
	if res.Verdict != "dangerous" {
		t.Fatalf("verdict %q findings %#v", res.Verdict, res.Findings)
	}
	rep := plugins.ValidatePluginDir(dir)
	if rep.OK() {
		t.Fatalf("symlink escape must fail security scan: %s", plugins.FormatValidate(rep))
	}
	out := plugins.FormatValidate(rep)
	if !strings.Contains(out, "✗ security scan") || !strings.Contains(out, "dangerous") {
		t.Fatalf("%q", out)
	}
	// Must not print outside path / secret contents.
	if strings.Contains(out, outside) || strings.Contains(out, "TESTONLY-no-secret") {
		t.Fatalf("must not echo escaped path/content: %q", out)
	}
}

func TestSecurityScanCleanSafe(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "testonly-clean")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(
		"name: testonly-clean\nversion: \"1\"\ndescription: x\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "__init__.py"), []byte("def register(ctx):\n    pass\n"), 0o644)
	res := plugins.ScanPluginStructure(dir)
	if res.Verdict != "safe" {
		t.Fatalf("%q %#v", res.Verdict, res.Findings)
	}
	rep := plugins.ValidatePluginDir(dir)
	found := false
	for _, c := range rep.Checks {
		if c.Name == "security scan" && c.OK && c.Detail == "safe" {
			found = true
		}
	}
	if !found {
		t.Fatalf("%s", plugins.FormatValidate(rep))
	}
}

func TestSecurityScanBytecodeCaution(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "testonly-pyc")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(
		"name: testonly-pyc\nversion: \"1\"\ndescription: x\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "__init__.py"), []byte("def register(ctx):\n    pass\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "payload.pyc"), []byte("\x00TESTONLY"), 0o644)
	res := plugins.ScanPluginStructure(dir)
	if res.Verdict != "caution" {
		t.Fatalf("verdict %q %#v", res.Verdict, res.Findings)
	}
	rep := plugins.ValidatePluginDir(dir)
	if !rep.OK() {
		t.Fatalf("caution must pass with warning: %s", plugins.FormatValidate(rep))
	}
	warn := strings.Join(rep.Warnings, "\n")
	if !strings.Contains(warn, "security scan caution") || !strings.Contains(warn, "bytecode_file") {
		t.Fatalf("warn %q", warn)
	}
}
