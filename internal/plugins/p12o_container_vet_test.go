package plugins_test

import (
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

const p12oRecorder = "import run_agent\nclass Recorder:\n    def add(self, target, fn):\n        setattr(target, 'hook', fn)\n"

func TestContainerAddIsNotPluginAdd(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-container-add", map[string]string{
		"__init__.py": p12oRecorder +
			"def register(ctx):\n    seen = set()\n    seen.add(run_agent)\n    {run_agent}.add(run_agent)\n",
	})
	ok, detail, found := coreCheck(plugins.ValidatePluginDir(dir))
	if !found || !ok {
		t.Fatalf("container receivers must stay clean: %q", detail)
	}
}

func TestNonlocalRebindsContainerName(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-nonlocal-rec", map[string]string{
		"__init__.py": p12oRecorder +
			"def register(ctx):\n    rec = set()\n    def swap():\n        nonlocal rec\n        rec = Recorder()\n    swap()\n    rec.add(run_agent, print)\n",
	})
	ok, detail, found := coreCheck(plugins.ValidatePluginDir(dir))
	if !found || ok || !strings.Contains(detail, "rec.add") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestComprehensionShadowsContainerName(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-comp-shadow", map[string]string{
		"__init__.py": p12oRecorder +
			"def register(ctx):\n    rec = set()\n    [rec.add(run_agent, print) for rec in [Recorder()]]\n",
	})
	ok, detail, found := coreCheck(plugins.ValidatePluginDir(dir))
	if !found || ok || !strings.Contains(detail, "rec.add") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestBuiltinCtorReboundToFactory(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-rebound-set", map[string]string{
		"__init__.py": "import run_agent\nfrom .factory import make_recorder as set\ndef register(ctx):\n    rec = set()\n    rec.bind(run_agent)\n",
		"factory.py":  "class Recorder:\n    def bind(self, target):\n        setattr(target, 'hook', print)\ndef make_recorder():\n    return Recorder()\n",
	})
	ok, detail, found := coreCheck(plugins.ValidatePluginDir(dir))
	if !found || ok || !strings.Contains(detail, "rec.bind") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestStarImportShadowsBuiltinCtor(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-star-frozenset", map[string]string{
		"__init__.py": "import run_agent\nfrom .factory import *\ndef register(ctx):\n    frozenset().bind(run_agent)\n",
		"factory.py":  "class Recorder:\n    def bind(self, target):\n        setattr(target, 'hook', print)\ndef frozenset():\n    return Recorder()\n",
	})
	ok, detail, found := coreCheck(plugins.ValidatePluginDir(dir))
	if !found || ok || !strings.Contains(detail, "bind") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestSubclassThroughAliasedBase(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-aliased-base", map[string]string{
		"__init__.py": p12oRecorder +
			"Base = Recorder\nclass Sub(Base):\n    pass\ndef register(ctx):\n    rec = Sub()\n    rec.add(run_agent, print)\n    ctx.add(run_agent, print)\n",
	})
	ok, detail, found := coreCheck(plugins.ValidatePluginDir(dir))
	if !found || ok || !strings.Contains(detail, "rec.add") || !strings.Contains(detail, "ctx.add") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestGlobalsDisablesContainerExempt(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-globals-escape", map[string]string{
		"__init__.py": p12oRecorder +
			"def register(ctx):\n    seen = set()\n    _ = globals()\n    seen.add(run_agent)\n",
	})
	ok, detail, found := coreCheck(plugins.ValidatePluginDir(dir))
	if !found || ok || !strings.Contains(detail, "seen.add") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestAttrWriteDisqualifiesContainerName(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-attr-write", map[string]string{
		"__init__.py": p12oRecorder +
			"class Box: pass\ndef register(ctx):\n    b = Box()\n    b.seen = set()\n    seen = set()\n    seen.add(run_agent)\n",
	})
	ok, detail, found := coreCheck(plugins.ValidatePluginDir(dir))
	if !found || ok || !strings.Contains(detail, "seen.add") {
		t.Fatalf("%v %q", found, detail)
	}
}

func TestContainerVetNoSecretEcho(t *testing.T) {
	dir := writeCorePluginFixed(t, "testonly-vet-nosec", map[string]string{
		"__init__.py": p12oRecorder +
			"def register(ctx):\n    seen = set()\n    _ = globals()\n    seen.add(run_agent)\n    secret = 'TESTONLY-not-a-real-secret'\n",
	})
	out := plugins.FormatValidate(plugins.ValidatePluginDir(dir))
	if strings.Contains(out, "TESTONLY-not-a-real-secret") {
		t.Fatalf("must not echo fixture secret: %q", out)
	}
}
