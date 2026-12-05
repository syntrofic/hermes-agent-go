package plugins_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func writeDesktopPlugin(t *testing.T, name, jsBody string, rootEntry bool) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := "name: " + name + "\nversion: \"1.0.0\"\ndescription: TESTONLY\n"
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "__init__.py"), []byte("# TESTONLY\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if rootEntry {
		if err := os.WriteFile(filepath.Join(dir, "plugin.js"), []byte(jsBody), 0o644); err != nil {
			t.Fatal(err)
		}
	} else {
		desk := filepath.Join(dir, "desktop")
		if err := os.MkdirAll(desk, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(desk, "plugin.js"), []byte(jsBody), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func desktopCheck(rep *plugins.ValidationReport) (ok bool, detail string, found bool) {
	for _, c := range rep.Checks {
		if c.Name == "desktop surface" {
			return c.OK, c.Detail, true
		}
	}
	return false, "", false
}

func TestValidateDesktopCleanPass(t *testing.T) {
	dir := writeDesktopPlugin(t, "testonly-desk-ok",
		"export function register(ctx) { return ctx; }\n", false)
	rep := plugins.ValidatePluginDir(dir)
	if !rep.OK() {
		t.Fatalf("want pass: %s", plugins.FormatValidate(rep))
	}
	ok, detail, found := desktopCheck(rep)
	if !found || !ok || detail != "stays inside the plugin SDK surface" {
		t.Fatalf("desktop: ok=%v detail=%q found=%v\n%s", ok, detail, found, plugins.FormatValidate(rep))
	}
}

func TestValidateDesktopEvalFails(t *testing.T) {
	dir := writeDesktopPlugin(t, "testonly-desk-eval", "eval('TESTONLY')\n", true)
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := desktopCheck(rep)
	if !found || ok || !strings.Contains(detail, "dynamic code evaluation") {
		t.Fatalf("want eval fail: %#v %q", found, detail)
	}
	if strings.Contains(detail, "TESTONLY") && strings.Contains(strings.ToLower(detail), "eval('") {
		// detail should be rule+path:line only, not payload — allow path, not secret-shaped
	}
	if strings.Contains(detail, "sk-") || strings.Contains(strings.ToLower(detail), "password") {
		t.Fatalf("must not leak secrets: %q", detail)
	}
}

func TestValidateDesktopNewFunctionFails(t *testing.T) {
	dir := writeDesktopPlugin(t, "testonly-desk-fn", "const f = new Function('return 1')\n", false)
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := desktopCheck(rep)
	if !found || ok || !strings.Contains(detail, "dynamic code evaluation") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestValidateDesktopDynamicImportAllowAndRefuse(t *testing.T) {
	okDir := writeDesktopPlugin(t, "testonly-desk-sdk",
		"const m = await import('@hermes/plugin-sdk')\n", false)
	rep := plugins.ValidatePluginDir(okDir)
	ok, _, found := desktopCheck(rep)
	if !found || !ok {
		t.Fatalf("sdk import should pass: %s", plugins.FormatValidate(rep))
	}

	bad := writeDesktopPlugin(t, "testonly-desk-dyn",
		"const m = await import('lodash')\n", false)
	rep = plugins.ValidatePluginDir(bad)
	ok, detail, found := desktopCheck(rep)
	if !found || ok || !strings.Contains(detail, "dynamic import outside the SDK") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestValidateDesktopRemoteAndScript(t *testing.T) {
	dir := writeDesktopPlugin(t, "testonly-desk-remote",
		"import x from 'https://example.invalid/a.js'\n", true)
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := desktopCheck(rep)
	if !found || ok || !strings.Contains(detail, "remote import outside the SDK") {
		t.Fatalf("%v %q", found, detail)
	}

	dir2 := writeDesktopPlugin(t, "testonly-desk-script",
		"document.createElement('script')\n", false)
	rep2 := plugins.ValidatePluginDir(dir2)
	ok, detail, found = desktopCheck(rep2)
	if !found || ok || !strings.Contains(detail, "script injection") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestValidateDesktopReviewWarn(t *testing.T) {
	dir := writeDesktopPlugin(t, "testonly-desk-bridge",
		"window.hermesDesktop.open()\n", false)
	rep := plugins.ValidatePluginDir(dir)
	ok, _, found := desktopCheck(rep)
	if !found || !ok {
		t.Fatalf("review should warn not fail: %s", plugins.FormatValidate(rep))
	}
	warn := false
	for _, w := range rep.Warnings {
		if strings.Contains(w, "desktop surface review") && strings.Contains(w, "raw bridge window.hermesDesktop") {
			warn = true
		}
	}
	if !warn {
		t.Fatalf("warnings: %#v", rep.Warnings)
	}
}

func TestValidateDesktopCommentEvalIgnored(t *testing.T) {
	dir := writeDesktopPlugin(t, "testonly-desk-comment",
		"// eval('x')\nexport const ok = 1\n", false)
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := desktopCheck(rep)
	if !found || !ok {
		t.Fatalf("commented eval should pass: %q %s", detail, plugins.FormatValidate(rep))
	}
}

func TestValidateDesktopSilentWithoutSurface(t *testing.T) {
	dir := writeLocalePlugin(t, "testonly-no-desk",
		"name: testonly-no-desk\nversion: \"1\"\ndescription: x\n", nil)
	rep := plugins.ValidatePluginDir(dir)
	_, _, found := desktopCheck(rep)
	if found {
		t.Fatalf("must stay silent without desktop surface: %s", plugins.FormatValidate(rep))
	}
}

func TestValidateDesktopSymlinkRootEntryIgnored(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "testonly-desk-sym")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte("name: testonly-desk-sym\nversion: \"1\"\ndescription: x\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "__init__.py"), []byte("#\n"), 0o644)
	outside := t.TempDir()
	_ = os.WriteFile(filepath.Join(outside, "plugin.js"), []byte("eval('x')\n"), 0o644)
	if err := os.Symlink(filepath.Join(outside, "plugin.js"), filepath.Join(dir, "plugin.js")); err != nil {
		t.Skip(err)
	}
	rep := plugins.ValidatePluginDir(dir)
	_, _, found := desktopCheck(rep)
	if found {
		t.Fatalf("symlink root plugin.js must not create desktop surface: %s", plugins.FormatValidate(rep))
	}
}
