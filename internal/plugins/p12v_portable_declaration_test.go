package plugins_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestPortableRelativeLocationFails(t *testing.T) {
	dir := writePortableMCP(t, "rel-loc", map[string]any{
		"worker": map[string]any{"type": "stdio", "command": "python"},
	}, map[string]any{
		"worker": map[string]any{
			"app": map[string]any{
				"linux": map[string]any{
					"presence": "executable",
					"location": "relative/TESTONLY",
				},
			},
			"requires": map[string]any{"app": true},
		},
	})
	rep := plugins.ValidatePluginDir(dir)
	out := plugins.FormatValidate(rep)
	if rep.OK() || !strings.Contains(out, "must be absolute") {
		t.Fatalf("want relative location fail, got OK=%v out=%q", rep.OK(), out)
	}
}

func TestPortableBadEndpointPathFails(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "tool")
	_ = os.WriteFile(exe, []byte("x"), 0o755)
	dir := writePortableMCP(t, "bad-ep", map[string]any{
		"worker": map[string]any{"type": "stdio", "command": "python"},
	}, map[string]any{
		"worker": map[string]any{
			"app": map[string]any{
				"linux": map[string]any{
					"presence": "executable",
					"location": exe,
					"liveness": map[string]any{
						"kind":          "server_json",
						"path":          "/var/TESTONLY/server.json",
						"endpoint_path": "/mcp?token=1",
					},
				},
			},
			"requires": map[string]any{"app": true},
		},
	})
	rep := plugins.ValidatePluginDir(dir)
	out := plugins.FormatValidate(rep)
	if rep.OK() || !strings.Contains(out, "endpoint_path") {
		t.Fatalf("want endpoint_path fail, got OK=%v out=%q", rep.OK(), out)
	}
}

func TestPortableListLocationAvailability(t *testing.T) {
	host, _ := portableFixtureOS()
	root := t.TempDir()
	missing := filepath.Join(root, "TESTONLY-missing")
	present := filepath.Join(root, "TESTONLY-tool")
	_ = os.WriteFile(present, []byte("x"), 0o755)
	dir := writePortableMCP(t, "list-loc", map[string]any{
		"worker": map[string]any{"type": "stdio", "command": "python"},
	}, map[string]any{
		"worker": map[string]any{
			"app": map[string]any{
				host: map[string]any{
					"presence": "executable",
					"location": []any{missing, present},
				},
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
	if !strings.HasPrefix(detail, "available, path ") || !strings.Contains(detail, "TESTONLY-tool") {
		t.Fatalf("want available with present path, got %q (OK=%v)", detail, rep.OK())
	}
}
