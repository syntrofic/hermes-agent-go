package plugins_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestDetectComponentsDashboardPayload(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "plugin.yaml"), []byte("name: TESTONLY-dash\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "dashboard"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "dashboard", "manifest.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got := plugins.DetectComponents(root, "fallback")
	if !got.Agent || got.AgentName != "TESTONLY-dash" {
		t.Fatalf("%+v", got)
	}
}
