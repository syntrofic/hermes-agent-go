package plugins_test

import (
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestDesktopFolderFromFakeGitURL(t *testing.T) {
	// Fake URL only — no clone / no HEAD.
	url := "https://example.invalid/TESTONLY/demo-plugin.git"
	if plugins.RepoNameFromURL(url) != "demo-plugin" {
		t.Fatal("repo")
	}
	if plugins.DesktopFolderName(url, "extensions/TESTONLY-desk") != "TESTONLY-desk" {
		t.Fatal("desk")
	}
	hint := plugins.GatewayReloadHint(nil, "TESTONLY-plug")
	if !strings.Contains(hint, "hermes gateway restart") {
		t.Fatalf("%q", hint)
	}
	act := plugins.ActivationHint(map[string]any{
		"activation": map[string]any{
			"live_now": map[string]any{
				"mcp_servers": []any{
					map[string]any{"name": "s1", "connected": true, "tools": []any{"a", "b"}},
				},
				"skills": []any{"sk"},
			},
		},
	}, false)
	if !strings.Contains(act, "Live in open chats now: 2 MCP tools, 1 skills.") {
		t.Fatalf("%q", act)
	}
}
