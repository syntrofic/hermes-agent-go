package plugins_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func writeCorePluginFixed(t *testing.T, name string, files map[string]string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(
		"name: "+name+"\nversion: \"1.0.0\"\ndescription: TESTONLY\n"), 0o644)
	for rel, body := range files {
		abs := filepath.Join(dir, filepath.FromSlash(rel))
		_ = os.MkdirAll(filepath.Dir(abs), 0o755)
		if err := os.WriteFile(abs, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func coreCheck(rep *plugins.ValidationReport) (ok bool, detail string, found bool) {
	for _, c := range rep.Checks {
		if c.Name == "no core override" {
			return c.OK, c.Detail, true
		}
	}
	return false, "", false
}

func TestValidateCoreOverrideClean(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-core-clean", map[string]string{
		"__init__.py": "x = 1\n",
	})
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := coreCheck(rep)
	if !found || !ok || detail != "no runtime rebinds of Hermes core" {
		t.Fatalf("%v %q\n%s", found, detail, plugins.FormatValidate(rep))
	}
}

func TestValidateCoreOverrideAttrAssign(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-core-attr", map[string]string{
		"__init__.py": "import tools\ntools.foo = 1\n",
	})
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := coreCheck(rep)
	if !found || ok || !strings.Contains(detail, "tools.foo") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestValidateCoreOverrideFromImport(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-core-from", map[string]string{
		"__init__.py": "from agent.core import AIAgent\nAIAgent.bar = 1\n",
	})
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := coreCheck(rep)
	if !found || ok || !strings.Contains(detail, "AIAgent.bar") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestValidateCoreOverrideSysModules(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-core-sys", map[string]string{
		"__init__.py": "import sys\nsys.modules['tools'] = object()\n",
	})
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := coreCheck(rep)
	if !found || ok || !strings.Contains(detail, "sys.modules['tools']") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestValidateCoreOverrideSetattrDelattr(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-core-setattr", map[string]string{
		"__init__.py": "import agent\nsetattr(agent, 'x', 1)\n",
	})
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := coreCheck(rep)
	if !found || ok || !strings.Contains(detail, "setattr(agent, ...)") {
		t.Fatalf("%v %q", found, detail)
	}

	dir2 := writeCorePluginFixed(t, "testonly-core-delattr", map[string]string{
		"__init__.py": "import agent\ndelattr(agent, 'y')\n",
	})
	rep2 := plugins.ValidatePluginDir(dir2)
	ok, detail, found = coreCheck(rep2)
	if !found || ok || !strings.Contains(detail, "delattr(agent, ...)") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestValidateCoreOverridePatch(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-core-patch", map[string]string{
		"__init__.py": "from unittest.mock import patch\npatch('tools.foo')\n",
	})
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := coreCheck(rep)
	if !found || ok || !strings.Contains(detail, "patch('tools.foo')") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestValidateCoreOverrideImportClosure(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-core-helper", map[string]string{
		"__init__.py": "from . import helper\n",
		"helper.py":   "import tools\ntools.x = 1\n",
	})
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := coreCheck(rep)
	if !found || ok || !strings.Contains(detail, "tools.x") || !strings.Contains(detail, "helper.py") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestValidateCoreOverrideIgnoresTests(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-core-tests", map[string]string{
		"__init__.py":       "x = 1\n",
		"tests/test_x.py":   "import tools\ntools.x = 1\n",
	})
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := coreCheck(rep)
	if !found || !ok {
		t.Fatalf("tests should be ignored: %q %s", detail, plugins.FormatValidate(rep))
	}
}

func TestValidateCoreOverrideNoSecretEcho(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-core-nosec", map[string]string{
		"__init__.py": "import tools\ntools.token = 'TESTONLY-not-a-real-secret'\n",
	})
	rep := plugins.ValidatePluginDir(dir)
	out := plugins.FormatValidate(rep)
	if strings.Contains(out, "TESTONLY-not-a-real-secret") {
		t.Fatalf("must not echo assigned value: %q", out)
	}
	if strings.Contains(out, "sk-") || strings.Contains(strings.ToLower(out), "password") {
		t.Fatalf("must not leak secrets: %q", out)
	}
}
