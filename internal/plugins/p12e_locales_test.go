package plugins_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func writeLocalePlugin(t *testing.T, name, yamlBody string, locales map[string]string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(yamlBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "__init__.py"), []byte("# TESTONLY\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if len(locales) > 0 {
		locDir := filepath.Join(dir, "locales")
		if err := os.MkdirAll(locDir, 0o755); err != nil {
			t.Fatal(err)
		}
		for fname, body := range locales {
			if err := os.WriteFile(filepath.Join(locDir, fname), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	return dir
}

func TestValidateLocalesPassAndSkipKeyCheck(t *testing.T) {
	dir := writeLocalePlugin(t, "testonly-locales-ok",
		"name: testonly-locales-ok\nversion: \"1.0.0\"\ndescription: TESTONLY\nprovides_locales:\n  - pl\n",
		map[string]string{
			"pl.yaml": "cli:\n  voice:\n    title: \"TESTONLY voice\"\n",
		})
	rep := plugins.ValidatePluginDir(dir)
	if !rep.OK() {
		t.Fatalf("want pass: %s", plugins.FormatValidate(rep))
	}
	found := false
	for _, c := range rep.Checks {
		if c.Name == "locale pl" && c.OK &&
			strings.Contains(c.Detail, "pl.yaml:") &&
			strings.Contains(c.Detail, "key(s)") &&
			strings.Contains(c.Detail, "key check skipped") {
			found = true
		}
	}
	if !found {
		t.Fatalf("locale check: %s", plugins.FormatValidate(rep))
	}
	out := plugins.FormatValidate(rep)
	if strings.Contains(out, "sk-") || strings.Contains(strings.ToLower(out), "password") {
		t.Fatalf("must not leak secrets: %q", out)
	}
}

func TestValidateLocalesMissingCore(t *testing.T) {
	dir := writeLocalePlugin(t, "testonly-locales-miss",
		"name: testonly-locales-miss\nversion: \"1\"\ndescription: x\nprovides_locales: [pl]\n",
		nil)
	rep := plugins.ValidatePluginDir(dir)
	if rep.OK() {
		t.Fatal("want fail")
	}
	found := false
	for _, c := range rep.Checks {
		if c.Name == "locale pl" && !c.OK &&
			strings.Contains(c.Detail, "provides_locales declares 'pl'") &&
			strings.Contains(c.Detail, "locales/pl.yaml is missing") {
			found = true
		}
	}
	if !found {
		t.Fatalf("%s", plugins.FormatValidate(rep))
	}
}

func TestValidateLocalesNonTextLeaf(t *testing.T) {
	dir := writeLocalePlugin(t, "testonly-locales-badleaf",
		"name: testonly-locales-badleaf\nversion: \"1\"\ndescription: x\nprovides_locales: [pl]\n",
		map[string]string{
			"pl.yaml": "cli:\n  count: 42\n",
		})
	rep := plugins.ValidatePluginDir(dir)
	found := false
	for _, c := range rep.Checks {
		if c.Name == "locale pl" && !c.OK && strings.Contains(c.Detail, "non-text value(s) at: cli.count") {
			found = true
		}
	}
	if !found {
		t.Fatalf("%s", plugins.FormatValidate(rep))
	}
}

func TestValidateLocalesUndeclaredWarn(t *testing.T) {
	dir := writeLocalePlugin(t, "testonly-locales-extra",
		"name: testonly-locales-extra\nversion: \"1\"\ndescription: x\nprovides_locales: [pl]\n",
		map[string]string{
			"pl.yaml": "a: \"b\"\n",
			"de.yaml": "x: \"y\"\n",
		})
	rep := plugins.ValidatePluginDir(dir)
	if !rep.OK() {
		t.Fatalf("want pass: %s", plugins.FormatValidate(rep))
	}
	warn := false
	for _, w := range rep.Warnings {
		if strings.Contains(w, "locales/ ships de") && strings.Contains(w, "not listed in provides_locales") {
			warn = true
		}
	}
	if !warn {
		t.Fatalf("undeclared warn: %#v", rep.Warnings)
	}
}

func TestValidateLocalesSurfaceAndEmptyProvides(t *testing.T) {
	dir := writeLocalePlugin(t, "testonly-locales-tui",
		"name: testonly-locales-tui\nversion: \"1\"\ndescription: x\nprovides_locales:\n  - id: pt-br\n",
		map[string]string{
			"pt-br.yaml":     "ok: \"yes\"\n",
			"pt-br.tui.yaml": "ui: \"TESTONLY\"\n",
		})
	rep := plugins.ValidatePluginDir(dir)
	if !rep.OK() {
		t.Fatalf("want pass: %s", plugins.FormatValidate(rep))
	}
	var sawCore, sawTui bool
	for _, c := range rep.Checks {
		if c.Name == "locale pt-br" && c.OK {
			sawCore = true
		}
		if c.Name == "locale pt-br.tui" && c.OK {
			sawTui = true
		}
	}
	if !sawCore || !sawTui {
		t.Fatalf("surfaces: %s", plugins.FormatValidate(rep))
	}

	dir2 := writeLocalePlugin(t, "testonly-locales-empty",
		"name: testonly-locales-empty\nversion: \"1\"\ndescription: x\nprovides_locales: []\n",
		nil)
	rep2 := plugins.ValidatePluginDir(dir2)
	found := false
	for _, c := range rep2.Checks {
		if c.Name == "locales" && !c.OK && strings.Contains(c.Detail, "no valid language id") {
			found = true
		}
	}
	if !found {
		t.Fatalf("%s", plugins.FormatValidate(rep2))
	}
}

func TestValidateLocalesSymlinkLocalesDirSkipped(t *testing.T) {
	dir := writeLocalePlugin(t, "testonly-locales-sym",
		"name: testonly-locales-sym\nversion: \"1\"\ndescription: x\nprovides_locales: [pl]\n",
		nil)
	outside := t.TempDir()
	_ = os.WriteFile(filepath.Join(outside, "pl.yaml"), []byte("a: b\n"), 0o644)
	if err := os.Symlink(outside, filepath.Join(dir, "locales")); err != nil {
		t.Skip("symlink:", err)
	}
	rep := plugins.ValidatePluginDir(dir)
	// symlink locales/ → treat as missing core
	found := false
	for _, c := range rep.Checks {
		if c.Name == "locale pl" && !c.OK && strings.Contains(c.Detail, "missing") {
			found = true
		}
	}
	if !found {
		t.Fatalf("symlink locales should not be followed: %s", plugins.FormatValidate(rep))
	}
}

func TestValidateWithoutProvidesLocalesSilent(t *testing.T) {
	dir := writeLocalePlugin(t, "testonly-no-locales",
		"name: testonly-no-locales\nversion: \"1\"\ndescription: x\n",
		map[string]string{"pl.yaml": "a: b\n"})
	rep := plugins.ValidatePluginDir(dir)
	if !rep.OK() {
		t.Fatalf("want pass: %s", plugins.FormatValidate(rep))
	}
	for _, c := range rep.Checks {
		if strings.HasPrefix(c.Name, "locale") || c.Name == "locales" {
			t.Fatalf("must stay silent without provides_locales: %s", plugins.FormatValidate(rep))
		}
	}
}
