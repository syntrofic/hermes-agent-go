package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/argparse"
	"github.com/syntrofic/hermes-agent-go/internal/gatewayattach"
)

func TestTUILaunchTTYSelection(t *testing.T) {
	t.Setenv("HERMES_HOME", t.TempDir())
	t.Setenv("HERMES_TUI", "1")
	c := &Ctx{Stdin: strings.NewReader(""), Args: argparse.Namespace{}}
	if useTUI(c) {
		t.Fatal("ambient preference captured a pipe")
	}
	c.Args["tui"] = true
	if !useTUI(c) {
		t.Fatal("explicit setting ignored")
	}
	c.Args["cli"] = true
	if useTUI(c) {
		t.Fatal("classic override ignored")
	}
	for _, args := range [][]string{{"--tui"}, {"chat", "--tui"}, {"--tui-native"}} {
		if code, so, se := run(args...); code != 0 || so != "hermes-tui: no TTY\n" || se != "" {
			t.Fatalf("%v %d %q %q", args, code, so, se)
		}
	}
}
func TestTUIEnvironment(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HERMES_HOME", dir)
	t.Setenv("HERMES_TUI_RESUME", "stale")
	t.Setenv("NODE_AUTH_TOKEN", "sensitive")
	t.Setenv("NODE_HOME", "local")
	t.Setenv("CUSTOM_PATH", "other")
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("terminal:\n  client_env_passthrough: [CUSTOM_PATH, NODE_AUTH_TOKEN]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c := &Ctx{Args: argparse.Namespace{"tui_native": true, "model": "local"}}
	m := map[string]string{}
	for _, entry := range tuiEnv(c, dir, "/exe", dir, "active", "", "hello") {
		k, v, _ := strings.Cut(entry, "=")
		m[k] = v
	}
	if m["HERMES_MODEL"] != "local" || m["HERMES_PYTHON"] != "/exe" || m["HERMES_TUI_RESUME"] != "" || m["HERMES_TUI_NATIVE"] != "1" || m["HERMES_TUI_QUERY"] != "hello" {
		t.Fatal("bad launch environment")
	}
	var data map[string]string
	if json.Unmarshal([]byte(m["HERMES_TUI_CLIENT_ENV"]), &data) != nil || data["NODE_AUTH_TOKEN"] != "" || data["NODE_HOME"] != "local" || data["CUSTOM_PATH"] != "other" {
		t.Fatal("bad toolchain environment")
	}
	if os.Getenv("HERMES_TUI_RESUME") != "stale" {
		t.Fatal("launch mutated parent")
	}
}

func TestGatewayEnsureLifecycle(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HERMES_HOME", dir)
	defer gatewayattach.StopLiveOwner(dir)
	if code, so, _ := run("gateway", "ensure", "--timeout", "0"); code != 2 || !strings.Contains(so, "invalid_invocation") {
		t.Fatalf("invalid: %d %s", code, so)
	}
	if code, so, se := run("gateway", "ensure", "--json", "--timeout", "2"); code != 0 || !strings.Contains(so, `"state":"ready"`) || strings.Contains(so, "ticket") || se != "" {
		t.Fatalf("ensure: %d %s %s", code, so, se)
	}
	if code, _, _ := run("gateway", "run"); code != 1 {
		t.Fatalf("duplicate owner: %d", code)
	}
}
