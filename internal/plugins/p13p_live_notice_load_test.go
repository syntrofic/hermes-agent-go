package plugins_test

import (
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestLiveNoticeFromFixtureActivation(t *testing.T) {
	got := plugins.LiveNotice(map[string]any{
		"key": "TESTONLY/plug",
		"live_now": map[string]any{
			"skills": []any{map[string]any{"name": "TESTONLY/plug:hello"}},
			"mcp_servers": []any{
				map[string]any{"name": "costs-api", "connected": true, "tools": []any{"ping"}},
			},
		},
	})
	if !strings.Contains(got, "plugin TESTONLY/plug was installed") {
		t.Fatalf("%q", got)
	}
	if !strings.Contains(got, "mcp__costs_api__*") && !strings.Contains(got, plugins.MCPToolPrefix("costs-api")+"*") {
		t.Fatalf("%q", got)
	}
	warn := plugins.UnknownManifestFieldsWarning("TESTONLY/plug", map[string]any{
		"name": "TESTONLY", "not_a_real_field": true,
	})
	if !strings.Contains(warn, "not_a_real_field") {
		t.Fatalf("%q", warn)
	}
}
