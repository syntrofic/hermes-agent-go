package plugins

import (
	"strings"
	"testing"
)

func TestAdmitRegisterCommandAndModes(t *testing.T) {
	if NormalizeSlashCommandName(" /Foo Bar ") != "foo-bar" {
		t.Fatalf("%q", NormalizeSlashCommandName(" /Foo Bar "))
	}
	if NormalizeSlashCommandName("/Foo Bar/") != "foo-bar/" {
		t.Fatalf("trailing %q", NormalizeSlashCommandName("/Foo Bar/"))
	}
	if NormalizeSlashCommandName("///") != "" {
		t.Fatal("empty")
	}
	clean, warn, ok := AdmitRegisterCommand("TESTONLY-plug", "  ", nil)
	if ok || clean != "" || warn != EmptyCommandNameWarning("TESTONLY-plug") {
		t.Fatalf("%q %q %v", clean, warn, ok)
	}
	builtins := map[string]struct{}{"help": {}, "btw": {}}
	clean, warn, ok = AdmitRegisterCommand("TESTONLY-plug", "/Help", builtins)
	if ok || clean != "help" || !strings.Contains(warn, "conflicts with a built-in") {
		t.Fatalf("%q %q %v", clean, warn, ok)
	}
	clean, warn, ok = AdmitRegisterCommand("TESTONLY-plug", "my-cmd", builtins)
	if !ok || clean != "my-cmd" || warn != "" {
		t.Fatalf("%q %q %v", clean, warn, ok)
	}
	if ResolveCommandArgumentMode("mixed", "") != "mixed" {
		t.Fatal("mixed")
	}
	if ResolveCommandArgumentMode("bogus", " <file> ") != "text" {
		t.Fatal("hint text")
	}
	if ResolveCommandArgumentMode("bogus", "") != "" {
		t.Fatal("none")
	}
	if ResolveCommandBusyPolicy("dispatch") != "dispatch" || ResolveCommandBusyPolicy("queue") != "" {
		t.Fatal("busy")
	}
}

func TestToolOverrideMCPAdmitAndEnvelope(t *testing.T) {
	if !ToolOverrideAllowed(true, nil) {
		t.Fatal("bundled")
	}
	if ToolOverrideAllowed(false, nil) {
		t.Fatal("deny")
	}
	if !ToolOverrideAllowed(false, map[string]any{"allow_tool_override": true}) {
		t.Fatal("legacy")
	}
	err := ToolOverrideDeniedError("TESTONLY-plug", "write_file", "TESTONLY-id")
	if !strings.Contains(err, "cannot override built-in tool") ||
		!strings.Contains(err, "plugins.entries.TESTONLY-id.allow_tool_override") ||
		!strings.Contains(err, "'TESTONLY-plug'") {
		t.Fatalf("%q", err)
	}
	if ShadowGlobalToolWarning("TESTONLY-plug", "web_search") !=
		"Plugin TESTONLY-plug tried to shadow global tool web_search without override=True" {
		t.Fatal("shadow")
	}
	if !ShouldSkipShadowGlobalTool(false, false, true) || ShouldSkipShadowGlobalTool(true, false, true) {
		t.Fatal("skip gate")
	}
	if RegisteredToolDebug("TESTONLY-plug", "demo", true) !=
		"Plugin TESTONLY-plug registered tool: demo (override)" {
		t.Fatal("debug")
	}

	denied := MCPAllowlistDeniedError("TESTONLY-plug", "fs", "TESTONLY-id")
	if !strings.Contains(denied, "not allowed to call MCP server") ||
		!strings.Contains(denied, "plugins.entries.TESTONLY-id.mcp_allowlist") {
		t.Fatalf("%q", denied)
	}
	if ParseMCPAllowlist(nil) != nil || ParseMCPAllowlist(map[string]any{"mcp_allowlist": "x"}) != nil {
		t.Fatal("parse deny")
	}
	al := ParseMCPAllowlist(map[string]any{"mcp_allowlist": []any{"fs", 1}})
	if len(al) != 2 || al[0] != "fs" || al[1] != "1" {
		t.Fatalf("%v", al)
	}
	if !MCPServerAllowed(al, "fs") || MCPServerAllowed(al, "other") {
		t.Fatal("allowed")
	}
	if ClampMCPCallTimeout(nil) != 30 || ClampMCPCallTimeout("bad") != 30 {
		t.Fatal("default")
	}
	if ClampMCPCallTimeout(0.5) != 1 || ClampMCPCallTimeout(900) != 600 || ClampMCPCallTimeout("12") != 12 {
		t.Fatal("clamp")
	}
	if MCPResultCharCap != 65536 {
		t.Fatal("cap")
	}
	small := NormalizeMCPEnvelope(`{"result":{"ok":true},"structuredContent":{"a":1}}`)
	if small["ok"] != true || small["truncated"] != nil {
		t.Fatalf("%v", small)
	}
	if _, ok := small["structuredContent"]; !ok {
		t.Fatal("structured")
	}
	errEnv := NormalizeMCPEnvelope(`{"error":"boom"}`)
	if errEnv["ok"] != false || errEnv["error"] != "boom" {
		t.Fatalf("%v", errEnv)
	}
	plain := NormalizeMCPEnvelope(nil)
	if plain["ok"] != true || plain["result"] != "" {
		t.Fatalf("%v", plain)
	}
	big := strings.Repeat("a", MCPResultCharCap+10)
	env := NormalizeMCPEnvelope(big)
	if env["truncated"] != true {
		t.Fatalf("%v", env)
	}
	res, _ := env["result"].(string)
	if !strings.HasSuffix(res, "… [truncated]") || len(res) != MCPResultCharCap+len("… [truncated]") {
		t.Fatalf("len=%d", len(res))
	}
}
