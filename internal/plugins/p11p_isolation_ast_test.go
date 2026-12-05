package plugins_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestAuditHermesModuleAttributePatch(t *testing.T) {
	home := t.TempDir()
	dir := writePlugin(t, home, "testonly-patch", "name: testonly-patch\nversion: \"1\"\n")
	src := "import tools as t\ndef register(ctx):\n    t.sentinel = 1\n"
	if err := os.WriteFile(filepath.Join(dir, "__init__.py"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	rep := plugins.AuditPluginDir(dir)
	if rep.Verdict != plugins.VerdictInProcess {
		t.Fatalf("%#v", rep)
	}
	joined := strings.Join(rep.Reasons, "\n")
	if !strings.Contains(joined, "patches tools.sentinel") {
		t.Fatalf("reasons %q", joined)
	}
	if !strings.Contains(joined, "__init__.py:3") {
		t.Fatalf("want line number: %q", joined)
	}
}

func TestAuditHermesModuleSetattr(t *testing.T) {
	home := t.TempDir()
	dir := writePlugin(t, home, "testonly-setattr", "name: testonly-setattr\nversion: \"1\"\n")
	src := "import tools\ndef register(ctx):\n    setattr(tools, 'sentinel', 1)\n"
	if err := os.WriteFile(filepath.Join(dir, "__init__.py"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	rep := plugins.AuditPluginDir(dir)
	if rep.Verdict != plugins.VerdictInProcess {
		t.Fatalf("%#v", rep)
	}
	joined := strings.Join(rep.Reasons, "\n")
	if !strings.Contains(joined, "setattr() on tools") {
		t.Fatalf("reasons %q", joined)
	}
}

func TestAuditAliasedRegistryCall(t *testing.T) {
	home := t.TempDir()
	dir := writePlugin(t, home, "testonly-aliasreg", "name: testonly-aliasreg\nversion: \"1\"\n")
	src := "import tools.registry as r\ndef register(ctx):\n    r.register()\n"
	if err := os.WriteFile(filepath.Join(dir, "__init__.py"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	rep := plugins.AuditPluginDir(dir)
	if rep.Verdict != plugins.VerdictInProcess {
		t.Fatalf("%#v", rep)
	}
	joined := strings.Join(rep.Reasons, "\n")
	if !strings.Contains(joined, "calls tools.registry.register() directly") {
		t.Fatalf("reasons %q", joined)
	}
}

func TestAuditImportedRegisterName(t *testing.T) {
	home := t.TempDir()
	dir := writePlugin(t, home, "testonly-fromreg", "name: testonly-fromreg\nversion: \"1\"\n")
	src := "from tools.registry import register as reg\ndef register(ctx):\n    reg()\n"
	if err := os.WriteFile(filepath.Join(dir, "__init__.py"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	rep := plugins.AuditPluginDir(dir)
	if rep.Verdict != plugins.VerdictInProcess {
		t.Fatalf("%#v", rep)
	}
	joined := strings.Join(rep.Reasons, "\n")
	if !strings.Contains(joined, "calls tools.registry.register() directly") {
		t.Fatalf("reasons %q", joined)
	}
}

func TestAuditModelProviderCreateClient(t *testing.T) {
	home := t.TempDir()
	dir := writePlugin(t, home, "testonly-mp", "name: testonly-mp\nversion: \"1\"\nkind: model-provider\n")
	src := "class Profile:\n    def create_client(self):\n        return None\ndef register(ctx):\n    return None\n"
	if err := os.WriteFile(filepath.Join(dir, "__init__.py"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	rep := plugins.AuditPluginDir(dir)
	if rep.Verdict != plugins.VerdictInProcess {
		t.Fatalf("%#v", rep)
	}
	joined := strings.Join(rep.Reasons, "\n")
	if !strings.Contains(joined, "Profile.create_client()") {
		t.Fatalf("reasons %q", joined)
	}
}

func TestAuditModelProviderRegisterExempt(t *testing.T) {
	home := t.TempDir()
	dir := writePlugin(t, home, "testonly-mpreg", "name: testonly-mpreg\nversion: \"1\"\nkind: model-provider\n")
	src := "import providers\ndef register(ctx):\n    providers.register_provider('testonly')\n"
	if err := os.WriteFile(filepath.Join(dir, "__init__.py"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	rep := plugins.AuditPluginDir(dir)
	if rep.Verdict != plugins.VerdictHost {
		t.Fatalf("model-provider register_provider must be exempt: %#v", rep)
	}
}

func TestAuditUnsupportedCtxHasLineNumber(t *testing.T) {
	home := t.TempDir()
	dir := writePlugin(t, home, "testonly-ctxline", "name: testonly-ctxline\nversion: \"1\"\n")
	src := "def register(ctx):\n    ctx.register_platform(adapter)\n"
	if err := os.WriteFile(filepath.Join(dir, "__init__.py"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	rep := plugins.AuditPluginDir(dir)
	joined := strings.Join(rep.Reasons, "\n")
	if !strings.Contains(joined, "__init__.py:2 ctx.register_platform()") {
		t.Fatalf("want official line typography: %q", joined)
	}
}

func TestAuditFStringFallsBackStripScan(t *testing.T) {
	home := t.TempDir()
	dir := writePlugin(t, home, "testonly-fstr", "name: testonly-fstr\nversion: \"1\"\n")
	// gpython cannot parse f-strings; strip-scan fallback must still flag ctx.
	src := "def register(ctx):\n    x = f'hi'\n    ctx.register_platform(adapter)\n"
	if err := os.WriteFile(filepath.Join(dir, "__init__.py"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	rep := plugins.AuditPluginDir(dir)
	if rep.Verdict != plugins.VerdictInProcess {
		t.Fatalf("%#v", rep)
	}
	joined := strings.Join(rep.Reasons, "\n")
	if !strings.Contains(joined, "ctx.register_platform()") {
		t.Fatalf("fallback missed ctx: %q", joined)
	}
}
