package plugins

import (
	"strings"
	"testing"
	"time"
)

func TestConsentPromptTypographyAndGate(t *testing.T) {
	banner := ConsentPromptBanner("pre_tool_call", "TESTONLY-hook.sh")
	if !strings.Contains(banner, "⚠ Hermes is about to register a shell hook") ||
		!strings.Contains(banner, "Event:   pre_tool_call") ||
		!strings.Contains(banner, "Command: TESTONLY-hook.sh") {
		t.Fatalf("%q", banner)
	}
	if ConsentPromptQuestion() != "Allow this hook to run? [y/N]: " {
		t.Fatal("question")
	}
	if !ConsentAnswerAccepted(" Yes ") || !ConsentAnswerAccepted("y") || ConsentAnswerAccepted("n") {
		t.Fatal("answer")
	}

	auto := ResolveConsentPrompt("pre_tool_call", "TESTONLY-hook.sh", true, false, "")
	if !auto.Granted || !auto.AutoApproved || auto.BannerShown {
		t.Fatalf("%+v", auto)
	}
	deny := ResolveConsentPrompt("pre_tool_call", "TESTONLY-hook.sh", false, false, "y")
	if deny.Granted || deny.BannerShown {
		t.Fatalf("non-tty %+v", deny)
	}
	yes := ResolveConsentPrompt("pre_tool_call", "TESTONLY-hook.sh", false, true, "yes")
	if !yes.Granted || !yes.BannerShown || yes.Banner == "" {
		t.Fatalf("%+v", yes)
	}

	spec := ShellHookSpec{Event: "pre_tool_call", Command: "TESTONLY-hook.sh"}
	allowed := ApprovedPairs([]any{
		map[string]any{"event": "pre_tool_call", "command": "TESTONLY-hook.sh"},
	})
	g := ResolveConsentGate(spec, allowed, false, false, false, "")
	if !g.Consented || !g.FromAllowlist {
		t.Fatalf("%+v", g)
	}
	g = ResolveConsentGate(ShellHookSpec{Event: "pre_tool_call", Command: "other"}, nil, false, false, true, "y")
	if g.Consented {
		t.Fatal("no accept/prompt")
	}
	g = ResolveConsentGate(ShellHookSpec{Event: "pre_tool_call", Command: "other"}, nil, true, false, false, "")
	if !g.Consented || g.Prompt == nil || !g.Prompt.AutoApproved {
		t.Fatalf("%+v", g)
	}
	g = ResolveConsentGate(ShellHookSpec{Event: "pre_tool_call", Command: "other"}, nil, false, true, true, "y")
	if !g.Consented || g.Prompt == nil || !g.Prompt.BannerShown {
		t.Fatalf("%+v", g)
	}
}

func TestAllowlistEntryRevokeScriptPathAndLogs(t *testing.T) {
	mtime := "2026-01-01T00:00:00Z"
	entry := BuildAllowlistEntryShape("pre_tool_call", "TESTONLY-hook.sh", FormatUTCNowISO(time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)), &mtime)
	if entry["event"] != "pre_tool_call" || entry["script_mtime_at_approval"] != mtime {
		t.Fatalf("%v", entry)
	}
	if entry["approved_at"] != "2026-01-02T00:00:00Z" {
		t.Fatalf("%v", entry["approved_at"])
	}
	nilM := BuildAllowlistEntryShape("pre_tool_call", "TESTONLY-hook.sh", "t0", nil)
	if nilM["script_mtime_at_approval"] != nil {
		t.Fatal("nil mtime")
	}

	if CommandScriptPath("bash TESTONLY-hook.sh --flag") != "TESTONLY-hook.sh" {
		t.Fatal("ext")
	}
	if CommandScriptPath("python TESTONLY/dir/run") != "TESTONLY/dir/run" {
		t.Fatal("path-like")
	}
	if CommandScriptPath("TESTONLY-bin") != "TESTONLY-bin" {
		t.Fatal("first")
	}

	warn := AllowlistPersistFailedWarning(FixtureAllowlistPath("TESTONLY-home"), "TESTONLY-permission-denied")
	if !strings.Contains(warn, "Failed to persist") || !strings.Contains(warn, "TESTONLY-home/") ||
		strings.Contains(warn, "permission-denied") == false {
		t.Fatalf("%q", warn)
	}
	drift := HooksListMtimeDriftWarning("2026-01-01T00:00:00Z", "2026-02-01T00:00:00Z")
	if !strings.Contains(drift, "hermes hooks doctor") {
		t.Fatalf("%q", drift)
	}

	approvals := []any{
		map[string]any{"event": "pre_tool_call", "command": "TESTONLY-a.sh"},
		map[string]any{"event": "post_tool_call", "command": "TESTONLY-a.sh"},
		map[string]any{"event": "pre_tool_call", "command": "TESTONLY-b.sh"},
	}
	kept, removed := RevokeApprovalsForCommand(approvals, "TESTONLY-a.sh")
	if removed != 2 || len(kept) != 1 {
		t.Fatalf("kept=%v removed=%d", kept, removed)
	}
	if HooksRevokeNoteMessage() != "Note: a running gateway stops running it within about 30 seconds (unless "+
		"--accept-hooks / HERMES_ACCEPT_HOOKS / hooks_auto_accept approves every hook there); "+
		"other running processes keep it until they restart." {
		t.Fatalf("%q", HooksRevokeNoteMessage())
	}

	selected := SelectConsentedSpecs([]ShellHookSpec{
		{Event: "pre_tool_call", Command: "TESTONLY-a.sh"},
		{Event: "pre_tool_call", Command: "TESTONLY-b.sh"},
	}, ApprovedPairs([]any{map[string]any{"event": "pre_tool_call", "command": "TESTONLY-a.sh"}}),
		false, true, true, map[[2]string]string{{"pre_tool_call", "TESTONLY-b.sh"}: "yes"})
	if len(selected) != 2 {
		t.Fatalf("%v", selected)
	}
}
