package plugins_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func TestAuditPortableNoInit(t *testing.T) {
	home := t.TempDir()
	dir := writePlugin(t, home, "testonly-portable", "name: testonly-portable\nversion: \"1\"\n")
	rep := plugins.AuditPluginDir(dir)
	if rep.Verdict != plugins.VerdictPortable {
		t.Fatalf("%#v", rep)
	}
	line := plugins.FormatRunsIn(plugins.IsolationInProcess, rep)
	if line != "Runs in: Hermes process — portable plugin (no Python): runs anywhere" {
		t.Fatalf("%q", line)
	}
}

func TestAuditHostCleanInit(t *testing.T) {
	home := t.TempDir()
	dir := writePlugin(t, home, "testonly-host", "name: testonly-host\nversion: \"1\"\nkind: standalone\n")
	if err := os.WriteFile(filepath.Join(dir, "__init__.py"), []byte("def register(ctx):\n    return None\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rep := plugins.AuditPluginDir(dir)
	if rep.Verdict != plugins.VerdictHost {
		t.Fatalf("%#v", rep)
	}
	line := plugins.FormatRunsIn(plugins.IsolationInProcess, rep)
	if line != "Runs in: Hermes process — runs in the plugin host (plugins.isolation: host)" {
		t.Fatalf("%q", line)
	}
	hostLine := plugins.FormatRunsIn(plugins.IsolationHost, rep)
	if hostLine != "Runs in: plugin host — runs in the plugin host (plugins.isolation: host)" {
		t.Fatalf("%q", hostLine)
	}
}

func TestAuditInProcessPlatformKind(t *testing.T) {
	home := t.TempDir()
	dir := writePlugin(t, home, "testonly-plat", "name: testonly-plat\nversion: \"1\"\nkind: platform\n")
	if err := os.WriteFile(filepath.Join(dir, "__init__.py"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	rep := plugins.AuditPluginDir(dir)
	if rep.Verdict != plugins.VerdictInProcess {
		t.Fatalf("%#v", rep)
	}
	if !strings.Contains(rep.Summary(), "kind 'platform'") {
		t.Fatalf("%q", rep.Summary())
	}
	line := plugins.FormatRunsIn(plugins.IsolationHost, rep)
	if !strings.HasPrefix(line, "Runs in: refused (plugins.isolation: host) — in-process only:") {
		t.Fatalf("%q", line)
	}
}

func TestAuditUnsupportedCtxCall(t *testing.T) {
	home := t.TempDir()
	dir := writePlugin(t, home, "testonly-ctx", "name: testonly-ctx\nversion: \"1\"\n")
	src := "def register(ctx):\n    ctx.register_platform(adapter)\n"
	if err := os.WriteFile(filepath.Join(dir, "__init__.py"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	rep := plugins.AuditPluginDir(dir)
	if rep.Verdict != plugins.VerdictInProcess {
		t.Fatalf("%#v", rep)
	}
	joined := strings.Join(rep.Reasons, "\n")
	if !strings.Contains(joined, "ctx.register_platform()") {
		t.Fatalf("reasons %q", joined)
	}
}

func TestAuditIgnoresCtxInComment(t *testing.T) {
	home := t.TempDir()
	dir := writePlugin(t, home, "testonly-cmt", "name: testonly-cmt\nversion: \"1\"\n")
	src := "# ctx.register_platform(x)\ndef register(ctx):\n    \"\"\"ctx.register_platform docs\"\"\"\n    return None\n"
	if err := os.WriteFile(filepath.Join(dir, "__init__.py"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	rep := plugins.AuditPluginDir(dir)
	if rep.Verdict != plugins.VerdictHost {
		t.Fatalf("comment/docstring must not count: %#v", rep)
	}
}

func TestIsolationModeFromConfig(t *testing.T) {
	cfg := pyval.NewMap()
	pl := pyval.NewMap()
	pl.Set("isolation", "host")
	cfg.Set("plugins", pl)
	if got := plugins.IsolationMode(cfg); got != plugins.IsolationHost {
		t.Fatalf("%q", got)
	}
	t.Setenv("HERMES_PLUGIN_HOST_PROCESS", "1")
	if got := plugins.IsolationMode(cfg); got != plugins.IsolationInProcess {
		t.Fatalf("host process env: %q", got)
	}
}

func TestFormatShowIncludesRunsIn(t *testing.T) {
	e := plugins.Entry{Name: "x", Version: "1", Source: "user", Key: "x"}
	line := "Runs in: Hermes process — portable plugin (no Python): runs anywhere"
	out := plugins.FormatShow(e, plugins.ManifestMeta{}, "enabled", plugins.ShowExtra{RunsIn: line})
	if !strings.Contains(out, "Key: x\n"+line+"\nEmits:") {
		t.Fatalf("%q", out)
	}
}
