package plugins_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestPortableMinVersionNeedsVersionSource(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "tool")
	_ = os.WriteFile(exe, []byte("x"), 0o755)
	dir := writePortableMCP(t, "minver", map[string]any{
		"worker": map[string]any{"type": "stdio", "command": "python"},
	}, map[string]any{
		"worker": map[string]any{
			"app": map[string]any{
				"linux": map[string]any{"presence": "executable", "location": exe},
			},
			"requires": map[string]any{"app": true, "min_version": "1.0"},
		},
	})
	rep := plugins.ValidatePluginDir(dir)
	if rep.OK() {
		t.Fatal("expected fail")
	}
	out := plugins.FormatValidate(rep)
	want := "requires.min_version needs a version source under app.linux (kind is none)"
	if !strings.Contains(out, want) {
		t.Fatalf("want %q in %q", want, out)
	}
}

func TestPortableAvailabilityIncludesPath(t *testing.T) {
	host, _ := portableFixtureOS()
	exe := filepath.Join(t.TempDir(), "tool")
	_ = os.WriteFile(exe, []byte("x"), 0o755)
	dir := writePortableMCP(t, "avail-path", map[string]any{
		"worker": map[string]any{"type": "stdio", "command": "python"},
	}, map[string]any{
		"worker": map[string]any{
			"app": map[string]any{
				host: map[string]any{"presence": "executable", "location": exe},
			},
			"requires": map[string]any{"app": true},
		},
	})
	rep := plugins.ValidatePluginDir(dir)
	var detail string
	for _, c := range rep.Checks {
		if c.Name == "server availability: worker" {
			detail = c.Detail
		}
	}
	if !strings.HasPrefix(detail, "available, path ") {
		t.Fatalf("want available with path, got %q", detail)
	}
	if !strings.Contains(detail, filepath.Base(exe)) {
		t.Fatalf("path detail should name tool: %q", detail)
	}
}

func TestPortableAvailabilityNoPathEchoOnUnsupported(t *testing.T) {
	_, other := portableFixtureOS()
	dir := writePortableMCP(t, "unsup", map[string]any{
		"worker": map[string]any{"type": "stdio", "command": "python"},
	}, map[string]any{
		"worker": map[string]any{
			"app": map[string]any{
				other: map[string]any{
					"presence": "executable",
					"location": "/Applications/TESTONLY.app",
				},
			},
			"requires": map[string]any{"app": true},
		},
	})
	rep := plugins.ValidatePluginDir(dir)
	for _, c := range rep.Checks {
		if c.Name == "server availability: worker" {
			if c.Detail != "unsupported_os" {
				t.Fatalf("want unsupported_os, got %q", c.Detail)
			}
			return
		}
	}
	t.Fatal("missing availability check")
}
