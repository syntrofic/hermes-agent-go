package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
)

const memoryModule = `class Fixture(MemoryProvider):
    def is_available(self):
        return True
    def get_config_schema(self):
        return [
            {"key": "access_key", "secret": True, "required": True, "env_var": "TESTONLY_MEMORY_KEY"},
            {"key": "limit", "minimum": 1, "maximum": 8, "default": 3, "step": 1},
            {"key": "sync", "default": False},
            {"key": "mode", "default": "local", "choices": ["local", "team"]},
            {"key": "team_id", "required": True, "when": {"mode": "team"}},
            {"key": "weight", "default": 0.25},
        ]
`

func seedMemoryModule(t *testing.T, root string) {
	t.Helper()
	t.Setenv("TESTONLY_MEMORY_KEY", "")
	t.Setenv("HERMES_BUNDLED_MEMORY_PLUGINS", "")
	t.Setenv("HERMES_ENABLE_PROJECT_PLUGINS", "")
	plugin := filepath.Join(root, "plugins", "memory", "fixture")
	if err := os.MkdirAll(plugin, 0700); err != nil {
		t.Fatal(err)
	}
	dashboardSeed(t, filepath.Join(plugin, "__init__.py"), memoryModule)
	dashboardSeed(t, filepath.Join(root, "config.yaml"), "memory:\n  provider: stale\n")
	mem := filepath.Join(root, "memories")
	if err := os.MkdirAll(mem, 0700); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"MEMORY.md", "USER.md"} {
		dashboardSeed(t, filepath.Join(mem, file), "测试 / "+file)
	}
}

func TestDashboardMemoryMatchOfficial(t *testing.T) {
	var rows []struct {
		Method, Path string
		Body         json.RawMessage
		Status       int
		Reply        map[string]any
	}
	b, err := os.ReadFile("testdata/dashboard_memory.json")
	if err != nil || json.Unmarshal(b, &rows) != nil || len(rows) != 47 {
		t.Fatal("bad memory fixture")
	}
	root := dashboardEnvHome(t)
	seedMemoryModule(t, root)
	h := (&Server{token: fixtureToken}).Handler()
	for i, row := range rows {
		path := "/api/memory" + row.Path
		if dashboardSettingsCall(h, row.Method, path, "", string(row.Body)).Code != 401 {
			t.Fatal("anonymous request", path)
		}
		resp := dashboardSettingsCall(h, row.Method, path, fixtureToken, string(row.Body))
		var got map[string]any
		if strings.Contains(resp.Body.String(), "TESTONLY") {
			t.Fatal("secret leaked")
		}
		if json.Unmarshal(resp.Body.Bytes(), &got) != nil || resp.Code != row.Status || !reflect.DeepEqual(got, row.Reply) {
			t.Fatalf("%d %s %s got %d %s want %d %#v", i, row.Method, path, resp.Code, resp.Body.String(), row.Status, row.Reply)
		}
	}
	if dotenv.ParseFile(filepath.Join(root, ".env"))["TESTONLY_MEMORY_KEY"] != "TESTONLYfixture" {
		t.Fatal("missing credential")
	}
	cfg, err := os.ReadFile(filepath.Join(root, "config.yaml"))
	if err != nil || strings.Contains(string(cfg), "TESTONLY") || strings.Contains(string(cfg), "noise") {
		t.Fatal("invalid config")
	}
}

func TestDashboardMemoryProfileAndReset(t *testing.T) {
	root := dashboardEnvHome(t)
	other := seedFixtureProfile(t, "studio")
	seedMemoryModule(t, root)
	seedMemoryModule(t, other)
	h := (&Server{token: fixtureToken}).Handler()
	call := func(method, path, body string, status int) {
		t.Helper()
		resp := dashboardSettingsCall(h, method, "/api/memory"+path, fixtureToken, body)
		if resp.Code != status || strings.Contains(resp.Body.String(), "TESTONLY") {
			t.Fatalf("%s status %d", path, resp.Code)
		}
	}
	t.Setenv("TESTONLY_MEMORY_KEY", "TESTONLY-launch-only")
	call("PUT", "/provider?profile=studio", `{"provider":"fixture"}`, 400)
	call("PUT", "/provider", `{"provider":"fixture"}`, 200)
	call("PUT", "/providers/fixture/config?profile=studio", `{"values":{"access_key":"***"}}`, 400)
	call("PUT", "/providers/fixture/config?profile=studio", `{"values":{"access_key":"TESTONLY-studio"}}`, 200)
	if dotenv.ParseFile(filepath.Join(other, ".env"))["TESTONLY_MEMORY_KEY"] != "TESTONLY-studio" {
		t.Fatal("profile credential")
	}
	if _, err := os.Stat(filepath.Join(root, ".env")); !os.IsNotExist(err) {
		t.Fatal("touched launch environment")
	}
	call("POST", "/reset", "{}", 400)
	mem := filepath.Join(root, "memories", "MEMORY.md")
	user := filepath.Join(other, "memories", "USER.md")
	if err := os.Remove(user); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(mem, user); err != nil {
		t.Fatal(err)
	}
	call("POST", "/reset?profile=studio", "{}", 500)
	if _, err := os.Stat(filepath.Join(other, "memories", "MEMORY.md")); err != nil {
		t.Fatal("partial deletion")
	}
	call("POST", "/reset?profile=studio", `{"target":"memory"}`, 200)
	if _, err := os.Stat(mem); err != nil {
		t.Fatal("launch profile changed")
	}
	if _, err := os.Stat(filepath.Join(other, "memories", "MEMORY.md")); !os.IsNotExist(err) {
		t.Fatal("target not deleted")
	}
}
