package tools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTerminalDangerousApprovalPersistsSelectedScope(t *testing.T) {
	env := p5env(t)
	t.Setenv("HERMES_YOLO_MODE", "")
	marker := filepath.Join(env.Cwd, "approved.txt")
	env.Approval = func(pattern, title, description string) (string, bool) {
		if pattern != "dangerous: sudo" || title == "" || description == "" {
			t.Fatalf("approval = %q %q %q", pattern, title, description)
		}
		return "session", true
	}
	command := "printf approved > " + marker
	first := Terminal(map[string]any{"command": "sudo -n " + command}, env)
	var result map[string]any
	if err := json.Unmarshal([]byte(first), &result); err != nil {
		t.Fatalf("approved command returned invalid JSON: %s", first)
	}
	// This test exercises authorization, not privilege escalation. macOS may
	// refuse sudo without a password after the human approved the command.
	if result["exit_code"] != float64(0) && result["exit_code"] != float64(1) {
		t.Fatalf("approved command failed before execution: %s", first)
	}
	calls := 0
	env.Approval = func(string, string, string) (string, bool) { calls++; return "deny", true }
	second := Terminal(map[string]any{"command": "sudo -n " + command}, env)
	if calls != 0 {
		t.Fatalf("session grant prompted %d times", calls)
	}
	if err := json.Unmarshal([]byte(second), &result); err != nil {
		t.Fatalf("session grant did not apply: %s", second)
	}
}

func TestProtectedWriteApprovalAndDeny(t *testing.T) {
	env := p5env(t)
	t.Setenv("HERMES_YOLO_MODE", "")
	target := filepath.Join(env.Home, ".bashrc")
	if err := os.WriteFile(target, []byte("original\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ReadFile(map[string]any{"path": target}, env); !strings.Contains(got, "original") {
		t.Fatalf("read baseline = %s", got)
	}
	env.Approval = func(pattern, title, description string) (string, bool) {
		if pattern != "shell_rc_write" {
			t.Fatalf("pattern = %q", pattern)
		}
		return "once", true
	}
	got := WriteFile(map[string]any{"path": target, "content": "approved\n"}, env)
	if !asMap(t, got)["success"].(bool) {
		t.Fatalf("approved write failed: %s", got)
	}
	env.Approval = func(string, string, string) (string, bool) { return "deny", true }
	got = WriteFile(map[string]any{"path": target, "content": "denied\n"}, env)
	if !strings.Contains(got, "BLOCKED: write to shell startup file(s)") {
		t.Fatalf("denied write = %s", got)
	}
	if body, _ := os.ReadFile(target); string(body) != "approved\n" {
		t.Fatalf("denied write changed file: %q", body)
	}
}
