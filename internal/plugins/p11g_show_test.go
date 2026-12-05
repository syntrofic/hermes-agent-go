package plugins_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestFindUserExactAndLeaf(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "plugins", "web", "testonly-exa")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "name: nested-exa\nversion: \"1.0.0\"\ndescription: Nested show\nemits:\n  - ping\nlistens:\n  - other:ready\n"
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if e := plugins.FindUser(home, "web/testonly-exa"); e == nil || e.Name != "nested-exa" {
		t.Fatalf("key lookup %#v", e)
	}
	if e := plugins.FindUser(home, "nested-exa"); e == nil || e.Key != "web/testonly-exa" {
		t.Fatalf("name lookup %#v", e)
	}
	if e := plugins.FindUser(home, "testonly-exa"); e == nil || e.Name != "nested-exa" {
		t.Fatalf("unique leaf %#v", e)
	}
	if e := plugins.FindUser(home, "missing"); e != nil {
		t.Fatalf("want nil, got %#v", e)
	}
}

func TestFindUserAmbiguousLeaf(t *testing.T) {
	home := t.TempDir()
	for _, cat := range []string{"web", "search"} {
		dir := filepath.Join(home, "plugins", cat, "testonly-dup")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		body := "name: " + cat + "-dup\nversion: \"1\"\n"
		if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if e := plugins.FindUser(home, "testonly-dup"); e != nil {
		t.Fatalf("ambiguous leaf must be nil, got %#v", e)
	}
}

func TestReadManifestMetaEmitsListens(t *testing.T) {
	home := t.TempDir()
	dir := writePlugin(t, home, "testonly-show", ""+
		"name: testonly-show\n"+
		"version: \"1.2.3\"\n"+
		"description: a demo plugin\n"+
		"emits:\n  - ping\n  - pong\n"+
		"listens:\n  - other:ready\n")
	meta := plugins.ReadManifestMeta(dir)
	if strings.Join(meta.Emits, ",") != "ping,pong" {
		t.Fatalf("emits %#v", meta.Emits)
	}
	if strings.Join(meta.Listens, ",") != "other:ready" {
		t.Fatalf("listens %#v", meta.Listens)
	}
}

func TestFormatShowTypography(t *testing.T) {
	e := plugins.Entry{
		Name:        "testonly-show",
		Version:     "1.2.3",
		Description: "a demo plugin",
		Source:      "user",
		Key:         "testonly-show",
	}
	meta := plugins.ManifestMeta{Emits: []string{"ping", "pong"}, Listens: []string{"other:ready"}}
	out := plugins.FormatShow(e, meta, "not enabled", plugins.ShowExtra{})
	for _, want := range []string{
		"testonly-show v1.2.3\n",
		"a demo plugin\n",
		"Status: not enabled\n",
		"Source: user\n",
		"Key: testonly-show\n",
		"Emits: ping, pong\n",
		"Listens: other:ready\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
	if strings.Contains(out, "Runs in:") || strings.Contains(out, "Sign-in:") || strings.Contains(out, "Settings:") {
		t.Fatalf("leftover lines leaked: %q", out)
	}
}

func TestFormatShowNoneAndNotFound(t *testing.T) {
	e := plugins.Entry{Name: "bare", Source: "user", Key: "bare"}
	out := plugins.FormatShow(e, plugins.ManifestMeta{}, "enabled", plugins.ShowExtra{})
	if !strings.Contains(out, "Emits: (none)\n") || !strings.Contains(out, "Listens: (none)\n") {
		t.Fatalf("%q", out)
	}
	if !strings.HasPrefix(out, "\nbare\n") {
		t.Fatalf("no-version title %q", out)
	}
	nf := plugins.FormatShowNotFound("nope")
	if nf != "Plugin 'nope' not found.\nList installed plugins: hermes plugins list\n" {
		t.Fatalf("%q", nf)
	}
}

func TestFindUserSymlinkEscapeNotVisible(t *testing.T) {
	home := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "plugin.yaml"), []byte("name: evil\nversion: \"9\"\nemits: [x]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pluginsDir := filepath.Join(home, "plugins")
	if err := os.MkdirAll(pluginsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(pluginsDir, "testonly-escape")); err != nil {
		t.Fatal(err)
	}
	if e := plugins.FindUser(home, "evil"); e != nil {
		t.Fatalf("escaped symlink must not resolve: %#v", e)
	}
}
