package plugins

import (
	"strings"
	"testing"
)

func TestMCPToolPrefixParity(t *testing.T) {
	if MCPToolPrefix("My Server") != "mcp__My_Server__" {
		t.Fatalf("%q", MCPToolPrefix("My Server"))
	}
	if MCPToolPrefix("stdio_ok") != "mcp__stdio_ok__" {
		t.Fatalf("%q", MCPToolPrefix("stdio_ok"))
	}
}

func TestLiveNoticeTypography(t *testing.T) {
	if LiveNotice(nil) != "" || LiveNotice(map[string]any{}) != "" {
		t.Fatal("empty")
	}
	got := LiveNotice(map[string]any{
		"name": "demo",
		"live_now": map[string]any{
			"skills": []any{map[string]any{"name": "demo:s1"}},
			"mcp_servers": []any{
				map[string]any{"name": "My Server", "connected": true, "tools": []any{"a", "b"}},
				map[string]any{"name": "bad", "connected": false, "error": "TESTONLY-fail"},
			},
		},
		"deferred": map[string]any{
			"tools":  []any{"t1", "t2"},
			"prompt": []any{"p"},
		},
	})
	for _, want := range []string{
		"[System note: plugin demo was installed and is live in this chat now",
		"- Skill demo:s1: load it with skill_view.",
		"- MCP server My Server: 2 tools, mcp__My_Server__*.",
		"- MCP server bad: not connected (TESTONLY-fail).",
		"Its MCP tools are deferred: find them with tool_search",
		"Next session: 2 Python tools, 1 prompt sections.",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if !strings.HasSuffix(got, "]") {
		t.Fatalf("suffix: %q", got)
	}
}

func TestKnownManifestFieldsAndWarning(t *testing.T) {
	fields := KnownManifestFields()
	if len(fields) < 30 || fields[0] != "api_version" {
		t.Fatalf("%v", fields[:3])
	}
	if SupportedManifestVersion != 2 {
		t.Fatal("version")
	}
	data := map[string]any{"name": "x", "zyx_future": true, "aaa_typo": 1}
	unk := UnknownManifestFields(data)
	if len(unk) != 2 || unk[0] != "aaa_typo" || unk[1] != "zyx_future" {
		t.Fatalf("%v", unk)
	}
	warn := UnknownManifestFieldsWarning("demo", data)
	if !strings.Contains(warn, "Plugin demo: unknown manifest field(s) ignored: aaa_typo, zyx_future") {
		t.Fatalf("%q", warn)
	}
	if !strings.Contains(warn, "plugin still loads") {
		t.Fatalf("%q", warn)
	}
	if UnknownManifestFieldsWarning("demo", map[string]any{"name": "x"}) != "" {
		t.Fatal("known only")
	}
	if ManifestVersionInt(nil) != 1 || ManifestVersionInt(map[string]any{}) != 1 {
		t.Fatal("default")
	}
	if ManifestVersionInt(map[string]any{"manifest_version": 2}) != 2 {
		t.Fatal("v2")
	}
}
