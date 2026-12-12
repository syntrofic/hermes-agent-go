package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestHooksCLIImplemented(t *testing.T) {
	oneshotHome(t)
	for _, args := range [][]string{
		{"hooks"},
		{"hooks", "list"},
		{"hooks", "doctor"},
	} {
		code, so, se := run(args...)
		if code == 70 || strings.Contains(se, "not implemented yet") {
			t.Fatalf("%v still exit70: stderr=%q", args, se)
		}
		if code != 0 {
			t.Fatalf("%v exit %d stdout=%q stderr=%q", args, code, so, se)
		}
	}
	code, _, se := run("hooks", "test", "pre_tool_call")
	if code == 70 || strings.Contains(se, "not implemented yet") {
		t.Fatalf("hooks test still exit70: %q", se)
	}
	code, so, se := run("hooks", "revoke", "TESTONLY-cmd.sh")
	if code != 0 || !strings.Contains(so, "No allowlist entry") {
		t.Fatalf("revoke: exit=%d so=%q se=%q", code, so, se)
	}
}

func TestHooksFailClosedVsFailOpen(t *testing.T) {
	oneshotHome(t)
	hh := os.Getenv("HERMES_HOME")
	os.WriteFile(filepath.Join(hh, "config.yaml"), []byte(`hooks:
  pre_tool_call:
    - matcher: terminal
      command: /nonexistent/hook-closed.sh
      fail_closed: true
    - matcher: terminal
      command: /nonexistent/hook-open.sh
hooks_auto_accept: true
`), 0o644)
	code, so, se := run("hooks", "test", "pre_tool_call", "--for-tool", "terminal")
	if code != 0 {
		t.Fatalf("exit %d se=%q", code, se)
	}
	closed, open_, ok := strings.Cut(so, "/nonexistent/hook-open.sh")
	if !ok {
		t.Fatalf("split failed: %q", so)
	}
	if !strings.Contains(closed, "✗ error:") || !strings.Contains(open_, "✗ error:") {
		t.Fatalf("errors: %q", so)
	}
	if !strings.Contains(closed, `"action": "block"`) || !strings.Contains(closed, "failed closed") {
		t.Fatalf("fail-closed missing block: %q", closed)
	}
	if strings.Contains(open_, `"action": "block"`) || !strings.Contains(open_, "contributed nothing") {
		t.Fatalf("fail-open wrong: %q", open_)
	}
}

func TestHooksRevokeRemovesEntry(t *testing.T) {
	oneshotHome(t)
	hh := os.Getenv("HERMES_HOME")
	script := filepath.Join(hh, "hook.sh")
	os.WriteFile(script, []byte("#!/usr/bin/env bash\n"), 0o755)
	if err := plugins.RecordApproval("on_session_start", script); err != nil {
		t.Fatal(err)
	}
	code, so, se := run("hooks", "revoke", script)
	if code != 0 || !strings.Contains(so, "Removed 1") {
		t.Fatalf("exit=%d so=%q se=%q", code, so, se)
	}
	if plugins.AllowlistEntryFor("on_session_start", script) != nil {
		t.Fatal("still allowlisted")
	}
}
