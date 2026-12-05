package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func p11gHome(t *testing.T) string {
	t.Helper()
	home := oneshotHome(t)
	t.Setenv("OPENAI_API_KEY", "")
	os.Unsetenv("OPENAI_API_KEY")
	return home
}

func TestPluginsShowTypography(t *testing.T) {
	home := p11gHome(t)
	dir := filepath.Join(home, "plugins", "testonly-show")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "" +
		"name: testonly-show\n" +
		"version: \"1.2.3\"\n" +
		"description: a demo plugin\n" +
		"emits:\n  - ping\n  - pong\n" +
		"listens:\n  - other:ready\n"
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := "plugins:\n  enabled:\n    - testonly-show\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	code, so, se := run("plugins", "show", "testonly-show")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	for _, want := range []string{
		"testonly-show v1.2.3",
		"a demo plugin",
		"Status: enabled",
		"Source: user",
		"Key: testonly-show",
		"Emits: ping, pong",
		"Listens: other:ready",
	} {
		if !strings.Contains(so, want) {
			t.Fatalf("missing %q in %q", want, so)
		}
	}

	// alias info → same handler path
	code, so2, se := run("plugins", "info", "testonly-show")
	if code != 0 || se != "" || so2 != so {
		t.Fatalf("info alias exit %d stderr=%q so2=%q so=%q", code, se, so2, so)
	}
}

func TestPluginsShowNotFound(t *testing.T) {
	p11gHome(t)
	code, so, se := run("plugins", "show", "TESTONLY-missing")
	if code != 1 || se != "" {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	want := "Plugin 'TESTONLY-missing' not found.\nList installed plugins: hermes plugins list\n"
	if so != want {
		t.Fatalf("stdout %q", so)
	}
}

func TestPluginsShowNestedLeaf(t *testing.T) {
	home := p11gHome(t)
	dir := filepath.Join(home, "plugins", "web", "testonly-leaf")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "name: leaf-name\nversion: \"2\"\ndescription: Nested\nemits:\n  - a\n"
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	code, so, se := run("plugins", "show", "testonly-leaf")
	if code != 0 || se != "" {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	if !strings.Contains(so, "Key: web/testonly-leaf") || !strings.Contains(so, "Emits: a") {
		t.Fatalf("%q", so)
	}
}
