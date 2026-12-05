package plugins_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func pyDepsCheck(rep *plugins.ValidationReport) (ok bool, detail string, found bool) {
	for _, c := range rep.Checks {
		if c.Name == "python dependencies" {
			return c.OK, c.Detail, true
		}
	}
	return false, "", false
}

func TestValidatePythonDepsNoneDeclared(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-pydeps-none", map[string]string{
		"__init__.py": "# TESTONLY\n",
	})
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := pyDepsCheck(rep)
	if !found || !ok || detail != "none declared" {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestValidatePythonDepsManifestList(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "testonly-pydeps-manifest")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(
		"name: testonly-pydeps-manifest\nversion: \"1.0.0\"\ndescription: TESTONLY\n"+
			"python_dependencies:\n  - requests>=2\n  - hermes-agent==0.1\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "__init__.py"), []byte("#\n"), 0o644)
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := pyDepsCheck(rep)
	if !found || !ok || detail != "1 requirements from manifest" {
		t.Fatalf("%v %q (hermes-agent filtered)", found, detail)
	}
}

func TestValidatePythonDepsPyproject(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-pydeps-pyproject", map[string]string{
		"__init__.py": "#\n",
		"pyproject.toml": "[project]\nname = \"testonly-pydeps-pyproject\"\nversion = \"0.0.1\"\n" +
			"dependencies = [\"httpx>=0.27\", \"hermes-agent\"]\n",
	})
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := pyDepsCheck(rep)
	if !found || !ok || detail != "1 requirements from pyproject" {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestValidatePythonDepsExternal(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "testonly-pydeps-ext")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(
		"name: testonly-pydeps-ext\nversion: \"1\"\ndescription: TESTONLY\npython_runtime: external\n"+
			"python_dependencies:\n  - requests\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "__init__.py"), []byte("#\n"), 0o644)
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := pyDepsCheck(rep)
	if !found || !ok || detail != "external runtime (plugin manages its own)" {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestValidatePythonDepsDirectURLWarn(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "testonly-pydeps-url")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(
		"name: testonly-pydeps-url\nversion: \"1\"\ndescription: TESTONLY\n"+
			"python_dependencies:\n  - \"demo-pkg @ https://example.invalid/TESTONLY/demo.whl\"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "__init__.py"), []byte("#\n"), 0o644)
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := pyDepsCheck(rep)
	if !found || !ok || detail != "0 requirements from manifest" {
		t.Fatalf("%v %q", found, detail)
	}
	warn := false
	for _, w := range rep.Warnings {
		if strings.Contains(w, "direct URL requirement(s) are not managed by PM") &&
			strings.Contains(w, "example.invalid") {
			warn = true
		}
	}
	if !warn {
		t.Fatalf("URL warn missing: %#v", rep.Warnings)
	}
}

func TestValidatePythonDepsInvalidSpec(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "testonly-pydeps-bad")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(
		"name: testonly-pydeps-bad\nversion: \"1\"\ndescription: TESTONLY\n"+
			"python_dependencies:\n  - \"bad!!!\"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "__init__.py"), []byte("#\n"), 0o644)
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := pyDepsCheck(rep)
	if !found || ok || !strings.HasPrefix(detail, "declaration invalid:") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestValidatePythonDepsInvalidListType(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "testonly-pydeps-list")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(
		"name: testonly-pydeps-list\nversion: \"1\"\ndescription: TESTONLY\n"+
			"python_dependencies: not-a-list\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "__init__.py"), []byte("#\n"), 0o644)
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := pyDepsCheck(rep)
	if !found || ok || !strings.Contains(detail, "declaration invalid:") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestValidatePythonDepsSymlinkPyprojectIgnored(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-pydeps-sym", map[string]string{
		"__init__.py": "#\n",
	})
	outside := t.TempDir()
	_ = os.WriteFile(filepath.Join(outside, "pyproject.toml"), []byte(
		"[project]\nname=\"x\"\nversion=\"0\"\ndependencies=[\"httpx\"]\n"), 0o644)
	if err := os.Symlink(filepath.Join(outside, "pyproject.toml"), filepath.Join(dir, "pyproject.toml")); err != nil {
		t.Skip(err)
	}
	// also put manifest dep so we can see source=manifest (symlink pyproject ignored)
	_ = os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(
		"name: testonly-pydeps-sym\nversion: \"1.0.0\"\ndescription: TESTONLY\n"+
			"python_dependencies:\n  - requests\n"), 0o644)
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := pyDepsCheck(rep)
	if !found || !ok || detail != "1 requirements from manifest" {
		t.Fatalf("symlink pyproject must not be followed: %v %q", found, detail)
	}
}

func TestValidatePythonDepsNoSecretEchoOnInvalid(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "testonly-pydeps-nosec")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(
		"name: testonly-pydeps-nosec\nversion: \"1\"\ndescription: TESTONLY\n"+
			"python_dependencies:\n  - \"bad!!!\"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "__init__.py"), []byte("#\n"), 0o644)
	out := plugins.FormatValidate(plugins.ValidatePluginDir(dir))
	if strings.Contains(strings.ToLower(out), "password") || strings.Contains(out, "sk-") {
		t.Fatalf("must not leak secrets: %q", out)
	}
}
