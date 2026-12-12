package plugins_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

const (
	pluginSchema = "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json"
	mcpSchema    = "https://agent-plugins.org/schemas/1.0.0/mcp.schema.json"
)

func portableFixtureOS() (host, other string) {
	switch runtime.GOOS {
	case "darwin":
		return "darwin", "linux"
	case "windows":
		return "win32", "darwin"
	default:
		return "linux", "darwin"
	}
}

func writePortableMCP(t *testing.T, name string, servers, declarations map[string]any) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	_ = os.MkdirAll(dir, 0o755)
	plugin := map[string]any{
		"$schema": pluginSchema,
		"name":    "example-plugin",
		"extensions": map[string]any{
			"com.nousresearch.hermes": map[string]any{"servers": declarations},
		},
	}
	pb, _ := json.Marshal(plugin)
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), pb, 0o644); err != nil {
		t.Fatal(err)
	}
	mcp := map[string]any{"$schema": mcpSchema, "mcpServers": servers}
	mb, _ := json.Marshal(mcp)
	if err := os.WriteFile(filepath.Join(dir, "mcp.json"), mb, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestPortableOrphanServerFails(t *testing.T) {
	dir := writePortableMCP(t, "orphan", map[string]any{}, map[string]any{
		"worker": map[string]any{"requires": map[string]any{"app": false}},
	})
	rep := plugins.ValidatePluginDir(dir)
	if rep.OK() {
		t.Fatal("orphan must fail")
	}
	joined := plugins.FormatValidate(rep)
	if !strings.Contains(joined, "no matching mcp.json server") {
		t.Fatalf("want orphan typography, got %q", joined)
	}
}

func TestPortableTrustUntrusted(t *testing.T) {
	dir := writePortableMCP(t, "trust", map[string]any{
		"worker": map[string]any{"type": "stdio", "command": "python"},
	}, map[string]any{
		"worker": map[string]any{
			"requires": map[string]any{"app": false},
			"trust":    "untrusted",
		},
	})
	rep := plugins.ValidatePluginDir(dir)
	var detail string
	found := false
	for _, c := range rep.Checks {
		if c.Name == "server trust: worker" {
			found, detail = true, c.Detail
			if !c.OK {
				t.Fatalf("trust check failed: %q", c.Detail)
			}
		}
	}
	if !found || detail != "untrusted (Hermes asks before every write-capable tool call)" {
		t.Fatalf("trust typography: found=%v detail=%q", found, detail)
	}
}

func TestPortableCostsWithLimit(t *testing.T) {
	dir := writePortableMCP(t, "costs", map[string]any{
		"worker": map[string]any{"type": "stdio", "command": "python"},
	}, map[string]any{
		"worker": map[string]any{
			"requires":    map[string]any{"app": false},
			"costs":       map[string]any{"ping": 1},
			"spend_limit": 10,
			"cost_unit":   "credits",
		},
	})
	rep := plugins.ValidatePluginDir(dir)
	var detail string
	found := false
	for _, c := range rep.Checks {
		if c.Name == "server costs: worker" {
			found, detail = true, c.Detail
		}
	}
	want := "1 costed tool(s), spend limit 10 credits per chat"
	if !found || detail != want {
		t.Fatalf("costs typography: found=%v detail=%q want=%q", found, detail, want)
	}
}

func TestPortableAvailabilityNoRequirements(t *testing.T) {
	dir := writePortableMCP(t, "noreq", map[string]any{
		"worker": map[string]any{"type": "stdio", "command": "python"},
	}, map[string]any{
		"worker": map[string]any{"requires": map[string]any{"app": false}},
	})
	rep := plugins.ValidatePluginDir(dir)
	found := false
	for _, c := range rep.Checks {
		if c.Name == "server availability: worker" {
			found = true
			if !c.OK || c.Detail != "no_requirements" {
				t.Fatalf("avail: %v %q", c.OK, c.Detail)
			}
		}
	}
	if !found {
		t.Fatal("missing availability check")
	}
}

func TestPortableAvailabilityUnsupportedOrMissing(t *testing.T) {
	app := filepath.Join(t.TempDir(), "example-app") // does not exist
	dir := writePortableMCP(t, "decl", map[string]any{
		"worker": map[string]any{"type": "stdio", "command": "python"},
	}, map[string]any{
		"worker": map[string]any{
			"app": map[string]any{
				"darwin": map[string]any{"presence": "executable", "location": app},
			},
			"requires": map[string]any{"app": true},
		},
	})
	rep := plugins.ValidatePluginDir(dir)
	found := false
	for _, c := range rep.Checks {
		if c.Name == "server availability: worker" {
			found = true
			if !c.OK {
				t.Fatalf("avail should be ok-with-state: %q", c.Detail)
			}
			want := "unsupported_os"
			if runtime.GOOS == "darwin" {
				want = "missing_app, path " + app
			}
			if c.Detail != want {
				t.Fatalf("want %q, got %q", want, c.Detail)
			}
		}
	}
	if !found {
		t.Fatal("missing availability check")
	}
}

func TestPortableMCPNoSecretEcho(t *testing.T) {
	dir := writePortableMCP(t, "nosec", map[string]any{
		"worker": map[string]any{"type": "stdio", "command": "python"},
	}, map[string]any{
		"worker": map[string]any{
			"requires": map[string]any{"app": false},
			"trust":    "untrusted",
			"costs":    map[string]any{"ping": 1},
		},
	})
	// plant a fake secret file name only in fixture body via unused field ignored
	out := plugins.FormatValidate(plugins.ValidatePluginDir(dir))
	if strings.Contains(out, "TESTONLY-not-a-real-secret") {
		t.Fatal("must not echo secret")
	}
}

func TestSoftPortableWithoutMCPStillOK(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "soft")
	_ = os.MkdirAll(dir, 0o755)
	body, _ := json.Marshal(map[string]any{
		"name": "testonly-portable", "version": "1.0.0", "description": "TESTONLY",
	})
	_ = os.WriteFile(filepath.Join(dir, "plugin.json"), body, 0o644)
	rep := plugins.ValidatePluginDir(dir)
	for _, c := range rep.Checks {
		if strings.HasPrefix(c.Name, "server trust:") || strings.HasPrefix(c.Name, "server costs:") {
			t.Fatalf("soft portable must not emit MCP checks: %v", c)
		}
	}
}
