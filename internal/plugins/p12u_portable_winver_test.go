package plugins_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestPortablePEResourceUnderLinuxFails(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "tool")
	_ = os.WriteFile(exe, []byte("x"), 0o755)
	dir := writePortableMCP(t, "pe-linux", map[string]any{
		"worker": map[string]any{"type": "stdio", "command": "python"},
	}, map[string]any{
		"worker": map[string]any{
			"app": map[string]any{
				"linux": map[string]any{
					"presence": "executable",
					"location": exe,
					"version":  map[string]any{"kind": "pe_resource"},
				},
			},
			"requires": map[string]any{"app": true, "min_version": "1.0"},
		},
	})
	rep := plugins.ValidatePluginDir(dir)
	out := plugins.FormatValidate(rep)
	if rep.OK() || !strings.Contains(out, `version.kind "pe_resource" is only valid under app.win32`) {
		t.Fatalf("want pe under linux fail, got OK=%v out=%q", rep.OK(), out)
	}
}

func TestPortableUninstallMissingPrefixFails(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "tool")
	_ = os.WriteFile(exe, []byte("x"), 0o755)
	dir := writePortableMCP(t, "uninst-prefix", map[string]any{
		"worker": map[string]any{"type": "stdio", "command": "python"},
	}, map[string]any{
		"worker": map[string]any{
			"app": map[string]any{
				"win32": map[string]any{
					"presence": "executable",
					"location": `C:\TESTONLY\thing.exe`,
					"version":  map[string]any{"kind": "uninstall_registry"},
				},
				// also need a versioned source somewhere when min_version set — include darwin plist none? 
				// Official: win32-only uninstall without prefix fails at declaration before unversioned check.
				"linux": map[string]any{
					"presence": "executable",
					"location": exe,
					"version":  map[string]any{"kind": "none"},
				},
			},
			"requires": map[string]any{"app": true, "min_version": "1.0"},
		},
	})
	rep := plugins.ValidatePluginDir(dir)
	out := plugins.FormatValidate(rep)
	if rep.OK() || !strings.Contains(out, "display_name_prefix is required for uninstall_registry") {
		t.Fatalf("want prefix fail, got OK=%v out=%q", rep.OK(), out)
	}
}
