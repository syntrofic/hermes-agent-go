package plugins_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestPortableStdioCommandPathEscape(t *testing.T) {
	dir := writePortableMCP(t, "escape-cmd", map[string]any{
		"escape": map[string]any{"type": "stdio", "command": "./../outside"},
		"valid":  map[string]any{"type": "stdio", "command": "./bin/server", "cwd": "${PLUGIN_DATA}/state"},
	}, map[string]any{})
	rep := plugins.ValidatePluginDir(dir)
	foundEscape, foundValidOK := false, true
	for _, w := range rep.Warnings {
		if w == "mcp:escape: path escapes its resolved root" {
			foundEscape = true
		}
		if strings.HasPrefix(w, "mcp:valid:") {
			foundValidOK = false
		}
		if strings.Contains(w, "/../") || strings.Contains(w, "outside") {
			t.Fatalf("must not echo escaped path: %q", w)
		}
	}
	if !foundEscape {
		t.Fatalf("escape diagnostic missing: %v", rep.Warnings)
	}
	if !foundValidOK {
		t.Fatalf("valid ./ command must admit: %v", rep.Warnings)
	}
	// ensure no data dir mkdir from validate
	parent := filepath.Dir(dir)
	entries, _ := os.ReadDir(parent)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".validate-plugin-data") {
			t.Fatalf("validate must not create data dir: %s", e.Name())
		}
	}
}

func TestPortableStdioCwdPathEscape(t *testing.T) {
	dir := writePortableMCP(t, "escape-cwd", map[string]any{
		"cwd-escape": map[string]any{
			"type": "stdio", "command": "python", "cwd": "${PLUGIN_DATA}/../../etc",
		},
	}, map[string]any{})
	rep := plugins.ValidatePluginDir(dir)
	found := false
	for _, w := range rep.Warnings {
		if w == "mcp:cwd-escape: path escapes its resolved root" {
			found = true
		}
		if strings.Contains(w, "/etc") {
			t.Fatalf("must not echo path: %q", w)
		}
	}
	if !found {
		t.Fatalf("cwd escape diagnostic missing: %v", rep.Warnings)
	}
}

func TestPortableStdioOpaqueDotSlashUnderRoot(t *testing.T) {
	// Official: command ./$${PLUGIN_ROOT} with expand_placeholders=False stays under plugin root.
	dir := writePortableMCP(t, "opaque", map[string]any{
		"opaque-command": map[string]any{"type": "stdio", "command": "./${PLUGIN_ROOT}"},
	}, map[string]any{})
	rep := plugins.ValidatePluginDir(dir)
	for _, w := range rep.Warnings {
		if strings.HasPrefix(w, "mcp:opaque-command:") {
			t.Fatalf("opaque ./ under root must admit: %q", w)
		}
	}
}

func TestPortablePathExpandSymlinkEscape(t *testing.T) {
	dir := writePortableMCP(t, "symlink-esc", map[string]any{
		"link": map[string]any{"type": "stdio", "command": "./evil"},
	}, map[string]any{})
	outside := filepath.Join(t.TempDir(), "outside-target")
	_ = os.WriteFile(outside, []byte("x"), 0o644)
	link := filepath.Join(dir, "evil")
	if err := os.Symlink(outside, link); err != nil {
		t.Skip("symlink not available")
	}
	rep := plugins.ValidatePluginDir(dir)
	found := false
	for _, w := range rep.Warnings {
		if w == "mcp:link: path escapes its resolved root" {
			found = true
		}
		if strings.Contains(w, outside) || strings.Contains(w, "outside-target") {
			t.Fatalf("must not echo symlink target: %q", w)
		}
	}
	if !found {
		t.Fatalf("symlink escape diagnostic missing: %v", rep.Warnings)
	}
}
