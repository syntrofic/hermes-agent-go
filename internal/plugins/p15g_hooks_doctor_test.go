package plugins

import (
	"strings"
	"testing"
)

func TestHooksDoctorTypography(t *testing.T) {
	if HooksDoctorNothingMessage() != "No shell hooks configured — nothing to check." {
		t.Fatal("empty")
	}
	if HooksDoctorCheckingHeader(2) != "Checking 2 configured shell hook(s)..." {
		t.Fatal("header")
	}
	if HooksDoctorSummary(0) != "All shell hooks look healthy." {
		t.Fatal("healthy")
	}
	if !strings.Contains(HooksDoctorSummary(3), "3 issue(s) found") {
		t.Fatal("problems")
	}
	spec := ShellHookSpec{Event: "pre_tool_call", Command: "TESTONLY-hook.sh", Timeout: 5}
	if HooksDoctorSpecHeader(spec) != "  [pre_tool_call] TESTONLY-hook.sh" {
		t.Fatal("spec header")
	}

	// not allowlisted + missing executable
	lines, n := DoctorOneLines(spec, DoctorFixtureState{Executable: false})
	joined := strings.Join(lines, "\n")
	if n != 2 || !strings.Contains(joined, "✗ script missing") || !strings.Contains(joined, "✗ not allowlisted") ||
		!strings.Contains(joined, "ℹ skipped JSON smoke test") {
		t.Fatalf("n=%d %q", n, joined)
	}

	// allowlisted + unchanged mtime + empty stdout smoke
	lines, n = DoctorOneLines(spec, DoctorFixtureState{
		Executable: true,
		AllowlistEntry: map[string]any{
			"approved_at":                 "2026-01-01T00:00:00Z",
			"script_mtime_at_approval":    "2026-01-01T00:00:00Z",
		},
		MtimeNow: "2026-01-01T00:00:00Z",
		Smoke:    &ShellHookSpawnDiag{ReturnCode: 0, ElapsedSeconds: 0.1},
	})
	joined = strings.Join(lines, "\n")
	if n != 0 || !strings.Contains(joined, "✓ allowlisted (approved 2026-01-01T00:00:00Z)") ||
		!strings.Contains(joined, "✓ script unchanged") || !strings.Contains(joined, "observer-only") {
		t.Fatalf("n=%d %q", n, joined)
	}

	// drift + bad JSON smoke
	lines, n = DoctorOneLines(spec, DoctorFixtureState{
		Executable: true,
		AllowlistEntry: map[string]any{
			"approved_at":              "t0",
			"script_mtime_at_approval": "2026-01-01T00:00:00Z",
		},
		MtimeNow: "2026-02-01T00:00:00Z",
		Smoke:    &ShellHookSpawnDiag{ReturnCode: 0, Stdout: "not-json", ElapsedSeconds: 0.2},
	})
	joined = strings.Join(lines, "\n")
	if n != 2 || !strings.Contains(joined, "⚠ script modified") || !strings.Contains(joined, "not valid JSON") {
		t.Fatalf("n=%d %q", n, joined)
	}

	d, _, _ := MtimeDrift("", "x")
	if d != -1 {
		t.Fatal("unknown drift")
	}
	if TruncateDisplay("abcdef", 5) != "ab..." {
		t.Fatalf("%q", TruncateDisplay("abcdef", 5))
	}
}

func TestHooksTestRevokeTypography(t *testing.T) {
	unk := HooksTestUnknownEventLines("not_a_real_hook")
	if !strings.Contains(unk[0], "Unknown event:") || !strings.Contains(unk[1], "Valid events:") {
		t.Fatalf("%v", unk)
	}
	none := HooksTestNoneConfiguredMessage("pre_tool_call", "write_file")
	if !strings.Contains(none[1], "--for-tool=write_file") {
		t.Fatalf("%v", none)
	}
	if HooksTestFiringHeader(2, "pre_tool_call") != "Firing 2 hook(s) for event 'pre_tool_call':" {
		t.Fatal("firing")
	}
	parsed := map[string]any{"action": "block", "message": "x"}
	lines := FormatHooksTestRunResult(ShellHookSpawnDiag{ReturnCode: 2, Stdout: "hi", ElapsedSeconds: 0.5}, parsed)
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "exit=2") || !strings.Contains(joined, "parsed (Hermes wire shape):") {
		t.Fatalf("%q", joined)
	}
	lines = FormatHooksTestRunResult(ShellHookSpawnDiag{Error: "command not found"}, nil)
	if !strings.Contains(lines[0], "✗ error:") || !strings.Contains(lines[1], "parsed: <none") {
		t.Fatalf("%v", lines)
	}
	if HooksRevokeNotFoundMessage("TESTONLY-cmd.sh") != "No allowlist entry found for command: TESTONLY-cmd.sh" {
		t.Fatal("revoke none")
	}
	if !strings.Contains(HooksRevokeRemovedMessage(2, "TESTONLY-cmd.sh"), "Removed 2") {
		t.Fatal("revoke removed")
	}
	if !strings.Contains(HooksRevokeNoteMessage(), "30 seconds") {
		t.Fatal("note")
	}
	p := DefaultHookTestPayload("pre_tool_call")
	if p["tool_name"] != "terminal" {
		t.Fatalf("%v", p)
	}
	specs := FilterShellHooksForTest([]ShellHookSpec{
		{Event: "pre_tool_call", Command: "TESTONLY-a.sh", HasMatcher: true, Matcher: "write_.*"},
		{Event: "pre_tool_call", Command: "TESTONLY-b.sh"},
		{Event: "post_tool_call", Command: "TESTONLY-c.sh"},
	}, "pre_tool_call", "write_file")
	if len(specs) != 2 {
		t.Fatalf("%v", specs)
	}
	if PayloadFileNotObjectWarning("TESTONLY.json") != "Warning: TESTONLY.json is not a JSON object; ignoring" {
		t.Fatal("payload warn")
	}
}
