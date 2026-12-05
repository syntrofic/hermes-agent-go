package plugins_test

import (
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestValidateParamPatcherBind(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-param-bind", map[string]string{
		"__init__.py": "import tools\n\ndef bind(mod, val):\n    mod.x = val\n\nbind(tools, 1)\n",
	})
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := coreCheck(rep)
	if !found || ok || !strings.Contains(detail, "bind(tools, ...)") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestValidateParamPatcherSetattr(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-param-setattr", map[string]string{
		"__init__.py": "import tools\n\ndef bind(mod, val):\n    setattr(mod, \"x\", val)\n\nbind(tools, 1)\n",
	})
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := coreCheck(rep)
	if !found || ok || !strings.Contains(detail, "bind(tools, ...)") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestValidateParamMutatorTouch(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-param-touch", map[string]string{
		"__init__.py": "import tools\n\ndef touch(mod):\n    mod._cache.clear()\n\ntouch(tools)\n",
	})
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := coreCheck(rep)
	if !found || ok || !strings.Contains(detail, "touch(tools, ...)") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestValidateParamPatcherNonCoreArgClean(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-param-noncore", map[string]string{
		"__init__.py": "import tools\n\ndef bind(mod, val):\n    mod.x = val\n\nbind(object(), 1)\n",
	})
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := coreCheck(rep)
	if !found || !ok {
		t.Fatalf("non-core arg must stay clean: %q", detail)
	}
}

func TestValidateParamPatcherNoRebindClean(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-param-norebind", map[string]string{
		"__init__.py": "import tools\n\ndef bind(mod, val):\n    x = 1\n\nbind(tools, 1)\n",
	})
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := coreCheck(rep)
	if !found || !ok {
		t.Fatalf("no rebind body must stay clean: %q", detail)
	}
}

func TestValidateParamMutatorCoreReturnArg(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-param-corecall", map[string]string{
		"__init__.py": "from hermes_cli.plugins import get_plugin_manager\n\ndef mutate(mgr):\n    mgr._hooks[\"x\"].append(1)\n\nmutate(get_plugin_manager())\n",
	})
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := coreCheck(rep)
	if !found || ok || !strings.Contains(detail, "mutate(<core>, ...)") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestValidateParamPatcherMethod(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-param-method", map[string]string{
		"__init__.py": "import tools\nclass T:\n    def bind(self, mod, val):\n        mod.x = val\nT().bind(tools, 1)\n",
	})
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := coreCheck(rep)
	if !found || ok || !strings.Contains(detail, "bind(tools, ...)") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestValidateParamPatcherNoValueEcho(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-param-nosec", map[string]string{
		"__init__.py": "import tools\n\ndef bind(mod, val):\n    mod.x = val\n\nbind(tools, 'TESTONLY-not-a-real-secret')\n",
	})
	out := plugins.FormatValidate(plugins.ValidatePluginDir(dir))
	if strings.Contains(out, "TESTONLY-not-a-real-secret") {
		t.Fatalf("must not echo helper args: %q", out)
	}
}
