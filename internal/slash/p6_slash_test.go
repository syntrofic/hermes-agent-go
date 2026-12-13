package slash

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readGolden(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "golden", "p6", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRegistryMatchesGolden(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "golden", "slash_commands.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bytes.TrimSpace(raw), bytes.TrimSpace(slashCommandsJSON)) {
		t.Fatalf("embedded slash_commands.json drifted from testdata/golden/slash_commands.json")
	}
	var want []CommandDef
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	got := Registry()
	if len(got) != 90 || len(got) != len(want) {
		t.Fatalf("registry len=%d want 90/%d", len(got), len(want))
	}
	for i := range want {
		if got[i].Name != want[i].Name || got[i].GatewayOnly != want[i].GatewayOnly || got[i].CLIOnly != want[i].CLIOnly {
			t.Fatalf("entry %d: got %+v want %+v", i, got[i], want[i])
		}
		if gateString(got[i].Gate) != gateString(want[i].Gate) {
			t.Fatalf("entry %d %s gate: got %q want %q", i, got[i].Name, gateString(got[i].Gate), gateString(want[i].Gate))
		}
		if Resolve(got[i].Name) == nil || Resolve("/"+got[i].Name) == nil {
			t.Fatalf("lookup missed %s", got[i].Name)
		}
		for _, a := range got[i].Aliases {
			if Resolve(a) == nil || Resolve(strings.ReplaceAll(a, "_", "-")) == nil {
				t.Fatalf("alias lookup missed %s", a)
			}
		}
	}
	// Official v0.23.6 COMMAND_REGISTRY gateway_config_gate (only these two are non-None).
	wantGates := map[string]string{
		"verbose": "display.tool_progress_command",
		"skills":  "skills.write_approval",
	}
	for _, cmd := range got {
		want, gated := wantGates[cmd.Name]
		if !gated {
			if cmd.Gate != nil {
				t.Fatalf("%s: gate want nil got %q", cmd.Name, *cmd.Gate)
			}
			continue
		}
		if cmd.Gate == nil || *cmd.Gate != want {
			t.Fatalf("%s: gate want %q got %v", cmd.Name, want, cmd.Gate)
		}
		if !cmd.CLIOnly {
			t.Fatalf("%s: official gated commands are cli_only", cmd.Name)
		}
	}
	if Resolve("set_home") != nil {
		t.Fatalf("retired set_home must not resolve as a live command")
	}
}

func gateString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func TestLooksLikeSlashCommand(t *testing.T) {
	if !LooksLikeSlashCommand("/help") || !LooksLikeSlashCommand("/model gpt") {
		t.Fatal("expected slash commands")
	}
	if LooksLikeSlashCommand("help") || LooksLikeSlashCommand("/Users/x/file.md") || LooksLikeSlashCommand("") {
		t.Fatal("non-commands accepted")
	}
	if !Dispatch("hello", nil).NotSlash {
		t.Fatal("plain text should be NotSlash")
	}
}

func TestHelpGoldens(t *testing.T) {
	env := &Env{}
	got := Dispatch("/help", env).Output
	want := readGolden(t, "help.txt")
	if got != want {
		t.Fatalf("help typography mismatch\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
	got = Dispatch("/help help", env).Output
	want = readGolden(t, "help_filter_help.txt")
	if got != want {
		t.Fatalf("help filter typography mismatch\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
	got = Dispatch("/help skills", env).Output
	want = readGolden(t, "help_skills_empty.txt")
	if got != want {
		t.Fatalf("help skills typography mismatch\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
	// alias
	if Dispatch("/?", env).Output == Dispatch("/help", env).Output {
		t.Fatalf("/? is not an official help alias")
	}
}

func TestUnknownRetiredPrefixMessaging(t *testing.T) {
	env := &Env{}
	got := Dispatch("/modle", env).Output
	if !strings.Contains(got, "Unknown command /modle — nothing was sent. Did you mean /model?") {
		t.Fatalf("unknown typography: %q", got)
	}
	if !strings.Contains(got, "Type /help for the full list.") {
		t.Fatalf("pointer typography: %q", got)
	}
	got = Dispatch("/xyzzy-nope", env).Output
	if !strings.HasPrefix(got, "Unknown command /xyzzy-nope — nothing was sent.\n") {
		t.Fatalf("no-hint typography: %q", got)
	}
	if strings.Contains(got, "Did you mean") {
		t.Fatalf("unexpected suggestion: %q", got)
	}

	got = Dispatch("/sessions", env).Output
	if strings.TrimSpace(got) != "`/sessions` is now `/resume`." {
		t.Fatalf("retired typography: %q", got)
	}
	got = Dispatch("/set_home", env).Output
	if strings.TrimSpace(got) != "`/set-home` is now `/sethome`." {
		t.Fatalf("retired underscore typography: %q", got)
	}

	got = Dispatch("/mute", env).Output
	if strings.TrimSpace(got) != "/mute runs in messaging chats (Telegram, Discord, Slack, …), not in the CLI — nothing was sent." {
		t.Fatalf("messaging typography: %q", got)
	}

	exp := Dispatch("/qui", env)
	if !exp.Exit || !strings.Contains(exp.Output, goodbye) {
		t.Fatalf("prefix /qui should expand to /quit: %+v", exp)
	}

	amb := Dispatch("/re", env)
	if !strings.HasPrefix(amb.Output, "Ambiguous command: /re\nDid you mean: ") {
		t.Fatalf("ambiguous typography: %q", amb.Output)
	}
}

func TestQuitExit(t *testing.T) {
	for _, name := range []string{"/quit", "/exit", "/QUIT"} {
		got := Dispatch(name, &Env{})
		if !got.Exit || got.DeleteSession || strings.TrimSpace(got.Output) != goodbye {
			t.Fatalf("%s: %+v", name, got)
		}
	}
	got := Dispatch("/exit --delete", &Env{})
	if !got.Exit || !got.DeleteSession || strings.TrimSpace(got.Output) != goodbye {
		t.Fatalf("delete: %+v", got)
	}
	got = Dispatch("/quit -d", &Env{})
	if !got.Exit || !got.DeleteSession {
		t.Fatalf("-d: %+v", got)
	}
	got = Dispatch("/exit --please", &Env{})
	if got.Exit || got.DeleteSession {
		t.Fatalf("bad arg must not exit: %+v", got)
	}
	if !strings.Contains(got.Output, "✗ Unknown argument: --please. Use /exit --delete to also remove session history.") {
		t.Fatalf("bad arg typography: %q", got.Output)
	}
}

func TestVersionProfileWhoami(t *testing.T) {
	env := &Env{
		VersionText:   "Hermes Agent v0.23.6 (2026.9.24) · stable · local a6d60eda2aa6",
		InstallDir:    "/tmp/hermes-test-install",
		InstallMethod: "binary",
		RuntimeLine:   "Go: testonly",
		Profile:       "default",
		HomeDisplay:   "/tmp/hermes-home",
		User:          "tester",
	}
	got := Dispatch("/version", env).Output
	if !strings.HasPrefix(got, env.VersionText+"\nInstall directory: /tmp/hermes-test-install\nInstall method: binary\nGo: testonly\n") {
		t.Fatalf("version typography: %q", got)
	}
	if Dispatch("/v", env).Output != got {
		t.Fatal("/v alias")
	}
	got = Dispatch("/profile", env).Output
	if strings.TrimSpace(got) != "Profile: default\nHome: /tmp/hermes-home" {
		t.Fatalf("profile typography: %q", got)
	}
	got = Dispatch("/whoami", env).Output
	if !strings.Contains(got, "  You:            cli (local terminal)") {
		t.Fatalf("whoami you: %q", got)
	}
	if !strings.Contains(got, "  User:           tester") || !strings.Contains(got, "  Tier:           unrestricted") || !strings.Contains(got, "  Slash commands: all available") {
		t.Fatalf("whoami typography: %q", got)
	}
}

func TestYoloTypography(t *testing.T) {
	env := &Env{}
	got := Dispatch("/yolo", env)
	if !env.YOLO || !strings.Contains(got.Output, "⚡ YOLO mode ON — all commands auto-approved. Use with caution.") {
		t.Fatalf("on: yolo=%v %q", env.YOLO, got.Output)
	}
	got = Dispatch("/yolo", env)
	if env.YOLO || !strings.Contains(got.Output, "⚠ YOLO mode OFF — dangerous commands will require approval.") {
		t.Fatalf("off: yolo=%v %q", env.YOLO, got.Output)
	}
	env = &Env{YOLOLocked: true, YOLO: true}
	got = Dispatch("/yolo", env)
	if !env.YOLO {
		t.Fatal("locked toggle must not clear process-level YOLO")
	}
	if !strings.Contains(got.Output, "⚡ YOLO is locked ON for this process (started with --yolo / HERMES_YOLO_MODE). /yolo cannot disable it — restart without the flag to re-enable approvals.") {
		t.Fatalf("locked typography: %q", got.Output)
	}
}

func TestCompressTitleModelMemorySkills(t *testing.T) {
	env := &Env{}
	got := Dispatch("/compress", env).Output
	if strings.TrimSpace(got) != compressNoAgent {
		t.Fatalf("no agent typography: %q", got)
	}
	env.HasAgent = true
	got = Dispatch("/compress", env).Output
	if strings.TrimSpace(got) != "(._.) Not enough conversation to compress (need at least 4 messages)." {
		t.Fatalf("too short typography: %q", got)
	}
	env.MessageCount = 10
	got = Dispatch("/compress", env).Output
	if !strings.Contains(got, "is not implemented yet") {
		t.Fatalf("enough history must stay explicit not-implemented, not a fake summary: %q", got)
	}

	env = &Env{SessionID: "sess-alpha"}
	got = Dispatch("/title", env).Output
	if !strings.Contains(got, "  Session ID: sess-alpha") || !strings.Contains(got, "  No title set. Usage: /title <your session title>") {
		t.Fatalf("title empty typography: %q", got)
	}
	gotR := Dispatch("/title Alpha chat", env)
	if strings.TrimSpace(gotR.Output) != "Session title set: Alpha chat" && !strings.Contains(gotR.Output, "Session title set: Alpha chat") {
		t.Fatalf("title set typography: %q", gotR.Output)
	}
	if env.Title != "Alpha chat" {
		t.Fatalf("title stored: %q", env.Title)
	}
	got = Dispatch("/title", env).Output
	if !strings.Contains(got, "  Title: Alpha chat") {
		t.Fatalf("title show typography: %q", got)
	}

	env = &Env{Model: "mock-model", Provider: "openai-codex"}
	got = Dispatch("/model", env).Output
	if !strings.Contains(got, "  Current model: mock-model") || !strings.Contains(got, "  Provider: openai-codex") {
		t.Fatalf("model status: %q", got)
	}
	if !strings.Contains(got, padRight("/model <name>", 36)+" switch model (this session)") {
		t.Fatalf("model usage typography: %q", got)
	}
	if !strings.Contains(got, "re-fetch live model lists") {
		t.Fatalf("refresh typography: %q", got)
	}
	got = Dispatch("/model other", env).Output
	if !strings.Contains(got, "is not available in this execution context") {
		t.Fatalf("switch must not fake success: %q", got)
	}

	if strings.TrimSpace(Dispatch("/memory", env).Output) != memoryNoPending {
		t.Fatalf("memory typography: %q", Dispatch("/memory", env).Output)
	}
	if !strings.Contains(Dispatch("/memory pending", env).Output, "is not implemented yet") {
		t.Fatalf("memory subcommand stays unimplemented")
	}

	if !strings.Contains(Dispatch("/skills", env).Output, skillsNone) {
		t.Fatalf("skills empty typography: %q", Dispatch("/skills", env).Output)
	}
	env.Skills = map[string]string{"/demo": "Use when testing."}
	if !strings.Contains(Dispatch("/skills", env).Output, "    "+padRight("/demo", 22)+" - Use when testing.") {
		t.Fatalf("skills list typography: %q", Dispatch("/skills", env).Output)
	}
}

func TestToolsAndToolsets(t *testing.T) {
	env := &Env{ToolNames: []string{"read_file", "write_file"}, ToolsetNames: []string{"web", "terminal"}, EnabledToolsets: map[string]bool{"web": true}}
	got := Dispatch("/tools", env).Output
	if !strings.Contains(got, toolsHeader) || !strings.Contains(got, "  read_file\n") || !strings.Contains(got, "Total: 2 tools") {
		t.Fatalf("tools typography: %q", got)
	}
	if !strings.Contains(Dispatch("/tools disable web_search", env).Output, "is not available in this execution context") {
		t.Fatalf("tools disable must not silently change policy")
	}
	got = Dispatch("/toolsets", env).Output
	if !strings.Contains(got, toolsetsHeader) || !strings.Contains(got, toolsetsLegend) {
		t.Fatalf("toolsets typography: %q", got)
	}
	if !strings.Contains(got, "* web") || !strings.Contains(got, "  terminal") && !strings.Contains(got, "  terminal\n") {
		// enabled marked with "* ", others with two spaces
		if !strings.Contains(got, "  * web") {
			t.Fatalf("enabled mark typography: %q", got)
		}
	}
}

func TestUnimplementedRegistered(t *testing.T) {
	env := &Env{}
	if result := Dispatch("/plan", env); result.Prompt != CommandPrompt("plan", "", "") || result.Prompt == "" || result.Exit || result.NotSlash {
		t.Fatal("plan must be routed as a prompt")
	}
	for _, name := range []string{"/blueprint", "/palette"} {
		got := Dispatch(name, env)
		if got.Exit || got.NotSlash {
			t.Fatalf("%s should stay in dispatch: %+v", name, got)
		}
		canon := Resolve(name).Name
		if !strings.Contains(got.Output, "Error: /"+canon+" is not available in this execution context.") {
			t.Fatalf("%s typography: %q", name, got.Output)
		}
	}
}
