package plugins_test

import (
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestValidateCorePrivateMutatorAppend(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-priv-append", map[string]string{
		"__init__.py": "from hermes_cli.plugins import get_plugin_manager\nget_plugin_manager()._hooks[\"x\"].append(1)\n",
	})
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := coreCheck(rep)
	if !found || ok || !strings.Contains(detail, "get_plugin_manager()._hooks[...].append(...)") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestValidateCorePrivateMutatorAssignedAlias(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-priv-alias", map[string]string{
		"__init__.py": "from hermes_cli.plugins import get_plugin_manager\nm = get_plugin_manager()\nm._hooks[\"x\"].append(1)\n",
	})
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := coreCheck(rep)
	if !found || ok || !strings.Contains(detail, "m._hooks[...].append(...)") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestValidateCorePrivateMutatorClear(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-priv-clear", map[string]string{
		"__init__.py": "import tools\ntools._cache.clear()\n",
	})
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := coreCheck(rep)
	if !found || ok || !strings.Contains(detail, "tools._cache.clear(...)") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestValidateCorePublicMutatorClean(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-pub-append", map[string]string{
		"__init__.py": "import tools\ntools.public.append(1)\n",
	})
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := coreCheck(rep)
	if !found || !ok {
		t.Fatalf("public mutator must stay clean: %q %s", detail, plugins.FormatValidate(rep))
	}
}

func TestValidateCorePrivateSetdefaultInner(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-priv-setdefault", map[string]string{
		"__init__.py": "from hermes_cli.plugins import get_plugin_manager\nget_plugin_manager()._hooks.setdefault(\"x\", []).append(1)\n",
	})
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := coreCheck(rep)
	if !found || ok {
		t.Fatalf("want fail: %q", detail)
	}
	// Official finds the inner setdefault, not the outer append.
	if !strings.Contains(detail, "setdefault(...)") {
		t.Fatalf("want setdefault finding: %q", detail)
	}
	if strings.Contains(detail, "append(...)") {
		t.Fatalf("outer append should not duplicate: %q", detail)
	}
}

func TestValidateCorePrivatePublicHooksClean(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-pub-hooks", map[string]string{
		"__init__.py": "from hermes_cli.plugins import get_plugin_manager\nm = get_plugin_manager()\nm.hooks.append(1)\n",
	})
	rep := plugins.ValidatePluginDir(dir)
	ok, detail, found := coreCheck(rep)
	if !found || !ok {
		t.Fatalf("non-private chain must stay clean: %q", detail)
	}
}

func TestValidateCorePrivateMutatorNoValueEcho(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-priv-nosec", map[string]string{
		"__init__.py": "import tools\ntools._cache.append('TESTONLY-not-a-real-secret')\n",
	})
	rep := plugins.ValidatePluginDir(dir)
	out := plugins.FormatValidate(rep)
	if strings.Contains(out, "TESTONLY-not-a-real-secret") {
		t.Fatalf("must not echo mutator args: %q", out)
	}
}
