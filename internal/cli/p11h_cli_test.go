package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func p11hHome(t *testing.T) string {
	t.Helper()
	home := oneshotHome(t)
	t.Setenv("OPENAI_API_KEY", "")
	os.Unsetenv("OPENAI_API_KEY")
	return home
}

func TestPluginsShowRunsInPortable(t *testing.T) {
	home := p11hHome(t)
	dir := filepath.Join(home, "plugins", "testonly-run-portable")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "name: testonly-run-portable\nversion: \"1.0.0\"\ndescription: portable\nemits:\n  - ping\n"
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	code, so, se := run("plugins", "show", "testonly-run-portable")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	want := "Runs in: Hermes process — portable plugin (no Python): runs anywhere"
	if !strings.Contains(so, want) {
		t.Fatalf("missing %q in %q", want, so)
	}
	if !strings.Contains(so, "Emits: ping") {
		t.Fatalf("P11g emits drifted: %q", so)
	}
}

func TestPluginsShowRunsInHost(t *testing.T) {
	home := p11hHome(t)
	dir := filepath.Join(home, "plugins", "testonly-run-host")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "name: testonly-run-host\nversion: \"2.0.0\"\n"
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "__init__.py"), []byte("def register(ctx):\n    pass\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, so, se := run("plugins", "show", "testonly-run-host")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	want := "Runs in: Hermes process — runs in the plugin host (plugins.isolation: host)"
	if !strings.Contains(so, want) {
		t.Fatalf("missing %q in %q", want, so)
	}
}

func TestPluginsShowRunsInRefusedUnderHostMode(t *testing.T) {
	home := p11hHome(t)
	dir := filepath.Join(home, "plugins", "testonly-run-plat")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "name: testonly-run-plat\nversion: \"1\"\nkind: platform\n"
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "__init__.py"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := "plugins:\n  isolation: host\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	code, so, se := run("plugins", "show", "testonly-run-plat")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	if !strings.Contains(so, "Runs in: refused (plugins.isolation: host) — in-process only:") {
		t.Fatalf("%q", so)
	}
	if !strings.Contains(so, "kind 'platform'") {
		t.Fatalf("%q", so)
	}
}
