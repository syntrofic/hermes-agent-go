package tuigateway

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/delegation"
)

func TestDelegationRPCUsesProfileScopedConfigAndPause(t *testing.T) {
	root := t.TempDir()
	profileB := filepath.Join(root, "profiles", "work")
	if err := os.MkdirAll(profileB, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "config.yaml"), []byte("delegation:\n  max_spawn_depth: 2\n  max_concurrent_children: 3\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profileB, "config.yaml"), []byte("delegation:\n  max_spawn_depth: 5\n  max_concurrent_children: 7\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", root)
	t.Setenv("HERMES_HOME", root)
	status := func(profile string) map[string]any {
		return rpcResult(t, HandleLine(testRPCJSON(t, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "delegation.status", "params": map[string]any{"profile": profile}})))
	}
	if got := status("default"); got["max_spawn_depth"] != float64(2) || got["max_concurrent_children"] != float64(3) {
		t.Fatalf("default delegation = %#v", got)
	}
	if got := status("work"); got["max_spawn_depth"] != float64(5) || got["max_concurrent_children"] != float64(7) {
		t.Fatalf("work delegation = %#v", got)
	}
	paused := rpcResult(t, HandleLine(`{"jsonrpc":"2.0","id":2,"method":"delegation.pause","params":{"profile":"work","paused":true}}`))
	t.Cleanup(func() { delegation.SetPaused(profileB, false) })
	if paused["paused"] != true || status("default")["paused"] != false || status("work")["paused"] != true || status("default")["max_spawn_depth"] != float64(2) {
		t.Fatalf("pause crossed profiles: %#v %#v", status("default"), status("work"))
	}
}
