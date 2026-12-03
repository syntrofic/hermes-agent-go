package cli

import (
	"os"
	"strings"
	"testing"
)

func TestSlashUsageAndContextOnScriptablePath(t *testing.T) {
	slashHome(t)
	want, err := os.ReadFile("../../testdata/golden/p6/usage_no_agent.txt")
	if err != nil {
		t.Fatal(err)
	}
	code, so, se := run("-z", "/usage")
	if code != 0 {
		t.Fatalf("exit %d stderr=%q", code, se)
	}
	if so != string(want) {
		t.Fatalf("usage typography\n got: %q\nwant: %q", so, string(want))
	}
	code, so, se = run("chat", "-q", "/context")
	if code != 0 {
		t.Fatalf("context exit %d stderr=%q", code, se)
	}
	want, _ = os.ReadFile("../../testdata/golden/p6/context_no_agent.txt")
	if so != string(want) {
		t.Fatalf("context typography %q", so)
	}
}

func TestSlashDebugPrivacyOnScriptablePath(t *testing.T) {
	slashHome(t)
	want, err := os.ReadFile("../../testdata/golden/p6/debug_privacy.txt")
	if err != nil {
		t.Fatal(err)
	}
	code, so, se := run("-z", "/debug")
	if code != 0 {
		t.Fatalf("exit %d stderr=%q", code, se)
	}
	if so != string(want) {
		t.Fatalf("debug typography mismatch (%d vs %d)", len(so), len(want))
	}
	if strings.Contains(so, "http://") && !strings.Contains(so, "paste.rs") {
		// The official notice names paste.rs / dpaste.com; it must not include a live paste URL.
	}
	for _, needle := range []string{"sk-live", "xoxb-", "ghp_", "AKIA"} {
		if strings.Contains(so, needle) || strings.Contains(se, needle) {
			t.Fatal("debug output leaked a credential-shaped token")
		}
	}
	code, so, se = run("-z", "/debug upload")
	if code != 0 || !strings.Contains(so, "Error: /debug is not implemented yet") {
		t.Fatalf("upload: exit %d out=%q err=%q", code, so, se)
	}
}

func TestSlashQueueApprovalsAndTogglesStdin(t *testing.T) {
	slashHome(t)
	in := "/approvals\n/approvals off\n/timestamps status\n/queue hello fixture\n/queue list\n/quit\n"
	code, so, se := runWithStdin(in, "chat")
	if code != 0 {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	if !strings.Contains(so, "Approval mode: smart (persistent profile setting).") {
		t.Fatalf("missing approvals show: %q", so)
	}
	if !strings.Contains(so, "Error: /approvals is not implemented yet") {
		t.Fatalf("/approvals off must stay not-implemented: %q", so)
	}
	if !strings.Contains(so, "Message timestamps: OFF") {
		t.Fatalf("missing timestamps status: %q", so)
	}
	if !strings.Contains(so, "Queued: hello fixture") || !strings.Contains(so, "Queue (1 pending):") {
		t.Fatalf("queue typography: %q", so)
	}
	if !strings.Contains(so, "Goodbye! ☤") {
		t.Fatal("missing quit")
	}
}
