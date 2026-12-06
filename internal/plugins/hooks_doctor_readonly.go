package plugins

import (
	"encoding/json"
	"fmt"
	"strings"
)

// HooksDoctorNothingMessage is doctor empty-config banner.
func HooksDoctorNothingMessage() string {
	return "No shell hooks configured — nothing to check."
}

// HooksDoctorCheckingHeader is doctor start line.
func HooksDoctorCheckingHeader(n int) string {
	return fmt.Sprintf("Checking %d configured shell hook(s)...", n)
}

// HooksDoctorSummary is the final healthy / problems line.
func HooksDoctorSummary(problems int) string {
	if problems == 0 {
		return "All shell hooks look healthy."
	}
	return fmt.Sprintf("%d issue(s) found.  Fix before relying on these hooks.", problems)
}

// HooksDoctorSpecHeader is "  [event] command".
func HooksDoctorSpecHeader(spec ShellHookSpec) string {
	return fmt.Sprintf("  [%s] %s", spec.Event, spec.Command)
}

// DoctorFixtureState supplies FS/allowlist/smoke facts without touching disk or spawning.
type DoctorFixtureState struct {
	Executable bool
	// AllowlistEntry nil → not allowlisted. Values may include approved_at / script_mtime_at_approval.
	AllowlistEntry map[string]any
	// MtimeNow is fixture script_mtime_iso; empty → unknown.
	MtimeNow string
	// Smoke is set only when allowlisted+executable; nil means skip evaluating smoke lines
	// (caller still gets the "skipped JSON smoke" line when not allowlisted).
	Smoke *ShellHookSpawnDiag
	// SmokeParsed is EvaluateShellHookResult over Smoke when provided.
	SmokeParsed map[string]any
}

// MtimeDrift is hooks._mtime_drift over fixture mtimes (no FS).
// drift: 1=changed, 0=unchanged, -1=unknown.
func MtimeDrift(mtimeAt, mtimeNow any) (drift int, at, now string) {
	at, _ = mtimeAt.(string)
	now, _ = mtimeNow.(string)
	if at == "" || now == "" {
		return -1, at, now
	}
	if now > at {
		return 1, at, now
	}
	if now == at {
		return 0, at, now
	}
	return -1, at, now
}

// DoctorOneLines is _doctor_one typography over DoctorFixtureState (no spawn / no FS).
// Returns lines and problem count. Smoke runs only when allowlisted; spawn results are fixtures.
func DoctorOneLines(spec ShellHookSpec, st DoctorFixtureState) (lines []string, problems int) {
	if st.Executable {
		lines = append(lines, "      ✓ script exists and is executable")
	} else {
		problems++
		lines = append(lines, "      ✗ script missing or not executable (chmod +x the file, or fix the path)")
	}
	entry := st.AllowlistEntry
	if entry != nil {
		approved := entry["approved_at"]
		if approved == nil || approved == "" {
			approved = "?"
		}
		lines = append(lines, fmt.Sprintf("      ✓ allowlisted (approved %v)", approved))
	} else {
		problems++
		lines = append(lines, "      ✗ not allowlisted — hook will NOT fire at runtime "+
			"(run with --accept-hooks once, or confirm at the TTY prompt)")
	}
	if entry != nil {
		if _, ok := entry["script_mtime_at_approval"]; ok && entry["script_mtime_at_approval"] != nil && entry["script_mtime_at_approval"] != "" {
			d, at, now := MtimeDrift(entry["script_mtime_at_approval"], st.MtimeNow)
			if d == 1 {
				problems++
				lines = append(lines, fmt.Sprintf(
					"      ⚠ script modified since approval (was %s, now %s) — review changes, "+
						"then `hermes hooks revoke` + re-approve to refresh", at, now))
			} else if d == 0 {
				lines = append(lines, "      ✓ script unchanged since approval")
			}
		}
	}
	if entry == nil {
		lines = append(lines, "      ℹ skipped JSON smoke test — not allowlisted yet. "+
			"Approve the hook first (via TTY prompt or --accept-hooks), "+
			"then re-run `hermes hooks doctor`.")
		return lines, problems
	}
	if !st.Executable || st.Smoke == nil {
		return lines, problems
	}
	r := *st.Smoke
	if r.TimedOut {
		problems++
		lines = append(lines, fmt.Sprintf(
			"      ✗ timed out after %gs on synthetic payload (timeout=%ds)",
			r.ElapsedSeconds, spec.Timeout))
		return lines, problems
	}
	if r.Error != "" {
		problems++
		lines = append(lines, fmt.Sprintf("      ✗ execution error: %s", r.Error))
		return lines, problems
	}
	stdout := strings.TrimSpace(r.Stdout)
	elapsed := r.ElapsedSeconds
	rc := r.ReturnCode
	if stdout == "" {
		lines = append(lines, fmt.Sprintf(
			"      ✓ ran clean with empty stdout (exit=%d, %gs) — hook is observer-only", rc, elapsed))
		return lines, problems
	}
	if isJSONObject(stdout) || json.Valid([]byte(stdout)) {
		// Official accepts any JSON value via json.loads success; prefer object-or-any.
		var v any
		if err := json.Unmarshal([]byte(stdout), &v); err == nil {
			lines = append(lines, fmt.Sprintf(
				"      ✓ produced valid JSON on synthetic payload (exit=%d, %gs)", rc, elapsed))
			return lines, problems
		}
	}
	problems++
	lines = append(lines, fmt.Sprintf(
		"      ✗ stdout was not valid JSON (exit=%d, %gs): %s",
		rc, elapsed, TruncateDisplay(stdout, 120)))
	return lines, problems
}

// TruncateDisplay is hooks._truncate.
func TruncateDisplay(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= 3 {
		return s[:n]
	}
	return s[:n-3] + "..."
}

// HooksRevokeNotFoundMessage / HooksRevokeRemovedMessage are revoke typography (no write).
func HooksRevokeNotFoundMessage(command string) string {
	return fmt.Sprintf("No allowlist entry found for command: %s", command)
}

func HooksRevokeRemovedMessage(removed int, command string) string {
	return fmt.Sprintf("Removed %d allowlist entry/entries for: %s", removed, command)
}

// HooksRevokeNoteMessage is the gateway note after revoke (static).
func HooksRevokeNoteMessage() string {
	return "Note: a running gateway stops running it within about 30 seconds (unless " +
		"--accept-hooks / HERMES_ACCEPT_HOOKS / hooks_auto_accept approves every hook there); " +
		"other live processes keep it until restart."
}

// HooksTestUnknownEventLines is hooks test unknown-event banner.
func HooksTestUnknownEventLines(event string) []string {
	return []string{
		fmt.Sprintf("Unknown event: %s", pyQuote(event)),
		fmt.Sprintf("Valid events: %s", strings.Join(sortedValidHooks(), ", ")),
	}
}

// HooksTestNoneConfiguredMessage is hooks test empty filter result.
func HooksTestNoneConfiguredMessage(event string, forTool string) []string {
	lines := []string{fmt.Sprintf("No shell hooks configured for event: %s", event)}
	if forTool != "" {
		lines = append(lines, fmt.Sprintf("(with matcher filter --for-tool=%s)", forTool))
	}
	return lines
}

// HooksTestFiringHeader is hooks test start line.
func HooksTestFiringHeader(n int, event string) string {
	return fmt.Sprintf("Firing %d hook(s) for event '%s':", n, event)
}

// FormatHooksTestRunResult is _print_run_result over a fixture diag + optional parsed.
func FormatHooksTestRunResult(r ShellHookSpawnDiag, parsed map[string]any) []string {
	var lines []string
	if r.Error != "" {
		lines = append(lines, fmt.Sprintf("      ✗ error: %s", r.Error))
	} else if r.TimedOut {
		lines = append(lines, fmt.Sprintf("      ✗ timed out after %gs", r.ElapsedSeconds))
	} else {
		lines = append(lines, fmt.Sprintf("      exit=%d  elapsed=%gs", r.ReturnCode, r.ElapsedSeconds))
		for _, stream := range []struct {
			name, text string
		}{
			{"stdout", r.Stdout},
			{"stderr", r.Stderr},
		} {
			text := strings.TrimSpace(stream.text)
			if text != "" {
				lines = append(lines, fmt.Sprintf("      %s: %s", stream.name, TruncateDisplay(text, 400)))
			}
		}
	}
	if parsed != nil {
		b, _ := json.Marshal(parsed)
		lines = append(lines, fmt.Sprintf("      parsed (Hermes wire shape): %s", string(b)))
	} else {
		lines = append(lines, "      parsed: <none — hook contributed nothing to the dispatcher>")
	}
	return lines
}

// DefaultHookTestPayload returns a synthetic payload for hooks test/doctor smoke.
// Only a small safe subset is inlined; unknown events get {"session_id":"test-session"}.
// No disk read / no spawn. Path-like values use TESTONLY- prefixes in curated entries.
func DefaultHookTestPayload(event string) map[string]any {
	switch event {
	case "pre_tool_call", "post_tool_call":
		p := map[string]any{
			"tool_name": "terminal", "args": map[string]any{"command": "echo hello"},
			"session_id": "test-session", "task_id": "test-task", "tool_call_id": "test-call",
		}
		if event == "post_tool_call" {
			p["result"] = `{"output": "hello"}`
			p["duration_ms"] = 42
		}
		return p
	case "pre_llm_call", "post_llm_call":
		return map[string]any{"session_id": "test-session"}
	default:
		if IsValidHookName(event) {
			return map[string]any{"session_id": "test-session"}
		}
		return map[string]any{"session_id": "test-session"}
	}
}

// FilterShellHooksForTest filters specs by event and optional for-tool matcher (no spawn).
func FilterShellHooksForTest(specs []ShellHookSpec, event, forTool string) []ShellHookSpec {
	var out []ShellHookSpec
	for _, s := range specs {
		if s.Event != event {
			continue
		}
		if forTool != "" {
			if _, scoped := ShellToolEvents[s.Event]; scoped {
				var name *string = &forTool
				re, norm, _ := CompileToolMatcher(InvalidMatcherWarningKind, s.Matcher)
				if s.HasMatcher && !MatchesTool(norm, re, name) {
					continue
				}
			}
		}
		out = append(out, s)
	}
	return out
}

// PayloadFileNotObjectWarning is hooks test --payload-file non-object warning.
func PayloadFileNotObjectWarning(path string) string {
	return fmt.Sprintf("Warning: %s is not a JSON object; ignoring", path)
}

// PayloadFileReadErrorMessage is hooks test payload-file read error typography.
func PayloadFileReadErrorMessage(errText string) string {
	return fmt.Sprintf("Error reading payload file: %s", errText)
}
