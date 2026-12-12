package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func logsHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	t.Setenv("HOME", filepath.Join(home, "uh"))
	t.Setenv("TERM", "dumb")
	t.Setenv("NO_COLOR", "1")
	t.Setenv("TZ", "UTC")
	t.Setenv("LANG", "C.UTF-8")
	if err := os.MkdirAll(filepath.Join(home, "logs"), 0o755); err != nil {
		t.Fatal(err)
	}
	return home
}

func writeAgentLog(t *testing.T, home, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(home, "logs", "agent.log"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLogsFiltersAndErrors(t *testing.T) {
	// Seeded, timestamp-fixed log (filter text does not depend on wall clock except --since).
	body := strings.Join([]string{
		"2026-12-04 10:00:00,000 DEBUG hermes_cli: debug-line",
		"2026-12-04 10:00:01,000 INFO hermes_cli: info-line session-aaa",
		"2026-12-04 10:00:02,000 WARNING tools.terminal_tool: warn-tools",
		"    continued without stamp",
		"2026-12-04 10:00:03,000 ERROR gateway.run: error-gateway",
		"2026-12-04 10:00:04,000 INFO [sess-alpha] hermes_cli: tagged",
	}, "\n") + "\n"

	t.Run("level_warning", func(t *testing.T) {
		home := logsHome(t)
		writeAgentLog(t, home, body)
		code, so, se := run("logs", "--level", "WARNING")
		if code != 0 || se != "" {
			t.Fatalf("code=%d stderr=%q", code, se)
		}
		wantHead := "--- " + home + "/logs/agent.log [level>=WARNING] (last 50) ---\n"
		if !strings.HasPrefix(so, wantHead) {
			t.Fatalf("header\n got %q\n want prefix %q", so, wantHead)
		}
		if !strings.Contains(so, "warn-tools") || !strings.Contains(so, "continued without stamp") || !strings.Contains(so, "error-gateway") {
			t.Errorf("missing warning+ lines: %q", so)
		}
		if strings.Contains(so, "debug-line") || strings.Contains(so, "info-line") {
			t.Errorf("debug/info should be filtered out: %q", so)
		}
	})

	t.Run("session_substring", func(t *testing.T) {
		home := logsHome(t)
		writeAgentLog(t, home, body)
		code, so, se := run("logs", "--session", "sess-alpha")
		if code != 0 || se != "" {
			t.Fatalf("code=%d stderr=%q", code, se)
		}
		if !strings.Contains(so, "[session=sess-alpha]") {
			t.Errorf("header %q", so)
		}
		if !strings.Contains(so, "tagged") || strings.Contains(so, "warn-tools") {
			t.Errorf("session filter mismatch: %q", so)
		}
	})

	t.Run("component_tools", func(t *testing.T) {
		home := logsHome(t)
		writeAgentLog(t, home, body)
		code, so, se := run("logs", "--component", "tools")
		if code != 0 || se != "" {
			t.Fatalf("code=%d stderr=%q", code, se)
		}
		if !strings.Contains(so, "[component=tools]") {
			t.Errorf("header %q", so)
		}
		if !strings.Contains(so, "warn-tools") || !strings.Contains(so, "continued without stamp") {
			t.Errorf("tools component should include continuation: %q", so)
		}
		if strings.Contains(so, "error-gateway") || strings.Contains(so, "info-line") {
			t.Errorf("non-tools leaked: %q", so)
		}
	})

	t.Run("since_relative", func(t *testing.T) {
		home := logsHome(t)
		now := time.Now()
		old := now.Add(-2 * time.Hour).Format("2006-01-02 15:04:05")
		fresh := now.Add(-5 * time.Minute).Format("2006-01-02 15:04:05")
		body := old + ",000 INFO hermes_cli: old-line\n" + fresh + ",000 INFO hermes_cli: fresh-line\n"
		writeAgentLog(t, home, body)
		code, so, se := run("logs", "--since", "1h")
		if code != 0 || se != "" {
			t.Fatalf("code=%d stderr=%q so=%q", code, se, so)
		}
		if !strings.Contains(so, "[since=1h]") {
			t.Errorf("header %q", so)
		}
		if !strings.Contains(so, "fresh-line") || strings.Contains(so, "old-line") {
			t.Errorf("since filter mismatch: %q", so)
		}
	})

	t.Run("invalid_since", func(t *testing.T) {
		writeAgentLog(t, logsHome(t), body)
		code, so, se := run("logs", "--since", "yesterday")
		if code != 1 || se != "" {
			t.Fatalf("code=%d stderr=%q", code, se)
		}
		want := "Invalid --since value: 'yesterday'. Use format like '1h', '30m', '2d'.\n"
		if so != want {
			t.Errorf("got %q want %q", so, want)
		}
	})

	t.Run("invalid_level", func(t *testing.T) {
		writeAgentLog(t, logsHome(t), body)
		code, so, se := run("logs", "--level", "verbose")
		if code != 1 || se != "" {
			t.Fatalf("code=%d stderr=%q", code, se)
		}
		want := "Invalid --level: 'verbose'. Use DEBUG, INFO, WARNING, ERROR, or CRITICAL.\n"
		if so != want {
			t.Errorf("got %q want %q", so, want)
		}
	})

	t.Run("unknown_component", func(t *testing.T) {
		writeAgentLog(t, logsHome(t), body)
		code, so, se := run("logs", "--component", "foo")
		if code != 1 || se != "" {
			t.Fatalf("code=%d stderr=%q", code, se)
		}
		want := "Unknown component: 'foo'. Available: agent, cli, cron, gateway, gui, tools\n"
		if so != want {
			t.Errorf("got %q want %q", so, want)
		}
	})

	t.Run("unknown_log", func(t *testing.T) {
		_ = logsHome(t)
		code, so, se := run("logs", "nope")
		if code != 1 || se != "" {
			t.Fatalf("code=%d stderr=%q", code, se)
		}
		want := "Unknown log: 'nope'. Available: agent, desktop, errors, gateway, gui, handoff, mcp, update\n"
		if so != want {
			t.Errorf("got %q want %q", so, want)
		}
	})

	t.Run("list_empty_dir", func(t *testing.T) {
		home := logsHome(t)
		code, so, se := run("logs", "list")
		if code != 0 || se != "" {
			t.Fatalf("code=%d stderr=%q", code, se)
		}
		want := "Log files in " + home + "/logs/:\n\n  (no log files yet — run 'hermes chat' to generate logs)\n"
		if so != want {
			t.Errorf("got %q want %q", so, want)
		}
	})

	t.Run("list_just_now", func(t *testing.T) {
		home := logsHome(t)
		body := "hello log\n"
		writeAgentLog(t, home, body)
		code, so, se := run("logs", "list")
		if code != 0 || se != "" {
			t.Fatalf("code=%d stderr=%q", code, se)
		}
		if !strings.Contains(so, "Log files in "+home+"/logs/:") {
			t.Errorf("header %q", so)
		}
		if !strings.Contains(so, "agent.log") || !strings.Contains(so, "10B") || !strings.Contains(so, "just now") {
			t.Errorf("list row %q", so)
		}
	})

	t.Run("list_no_dir", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HERMES_HOME", home)
		t.Setenv("HOME", filepath.Join(home, "uh"))
		code, so, se := run("logs", "list")
		if code != 0 || se != "" {
			t.Fatalf("code=%d stderr=%q", code, se)
		}
		want := "No logs directory at " + home + "/logs/\n"
		if so != want {
			t.Errorf("got %q want %q", so, want)
		}
	})

	t.Run("follow_missing", func(t *testing.T) {
		h := logsHome(t)
		code, so, se := run("logs", "-f")
		if code != 1 || se != "" || !strings.Contains(so, "Log file not found: "+filepath.Join(h, "logs", "agent.log")) {
			t.Fatalf("code=%d stdout=%q stderr=%q", code, so, se)
		}
	})
}

func TestSessionsExportMarkdownCLI(t *testing.T) {
	home := fixtureHome(t)
	out := filepath.Join(home, "exports")
	// The CLI uses time.Now for exported_at; compare the written file after
	// the unit test already pins the renderer. Here we check filename, exit, and message count line.
	code, so, se := run("sessions", "export", out, "--session-id", "sess-alpha", "--format", "md")
	if code != 0 || se != "" {
		t.Fatalf("code=%d stderr=%q so=%q", code, se, so)
	}
	wantPath := filepath.Join(out, "sess-alpha-alpha-chat.md")
	if !strings.Contains(so, "Exported 1 session (2 messages) to "+wantPath) {
		t.Errorf("summary %q", so)
	}
	b, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	man, err := os.ReadFile(filepath.Join(out, "manifest.jsonl"))
	if err != nil {
		t.Fatalf("manifest: %v", err)
	}
	if !strings.Contains(string(man), `"session_id":"sess-alpha"`) && !strings.Contains(string(man), `"session_id": "sess-alpha"`) {
		t.Errorf("manifest %s", man)
	}
	for _, needle := range []string{
		`session_id: "sess-alpha"`,
		`title: "Alpha chat"`,
		"### User — 2026-01-15T12:00:01Z",
		"Hello from alpha",
		"### Assistant — 2026-01-16T12:00:00Z",
		"## Export verification",
		"- SHA256 of exported body:",
	} {
		if !strings.Contains(text, needle) {
			t.Errorf("missing %q in\n%s", needle, text)
		}
	}

	// existing file without --force
	code, so, se = run("sessions", "export", out, "--session-id", "sess-alpha", "--format", "md")
	if code != 1 || se != "" {
		t.Fatalf("exists code=%d stderr=%q so=%q", code, se, so)
	}
	if !strings.Contains(so, "Export already exists:") || !strings.Contains(so, "Pass --force to overwrite.") {
		t.Errorf("exists text %q", so)
	}

	code, so, se = run("sessions", "export", "-", "--session-id", "sess-alpha", "--format", "md")
	if code != 1 || se != "" {
		t.Fatalf("stdout-dash code=%d stderr=%q", code, se)
	}
	if so != "Markdown/QMD export writes files; stdout (-) is only supported with --format jsonl.\n" {
		t.Errorf("dash %q", so)
	}

	code, so, se = run("sessions", "export", out, "--format", "md")
	if code != 1 || se != "" {
		t.Fatalf("bulk code=%d stderr=%q", code, se)
	}
	if !strings.Contains(so, "Refusing bulk export without a filter.") {
		t.Errorf("bulk %q", so)
	}
}
