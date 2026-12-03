package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/cron"
)

func cronHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	t.Setenv("HOME", filepath.Join(home, "uh"))
	t.Setenv("NO_COLOR", "1")
	t.Setenv("TERM", "dumb")
	t.Setenv("TZ", "UTC")
	return home
}

func TestCronCLIListEmptyTypography(t *testing.T) {
	cronHome(t)
	code, so, se := run("cron")
	if code != 0 {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	want := "No scheduled jobs in profile 'default'.\nCreate one with 'hermes cron create ...' or the /cron command in chat.\n"
	if so != want {
		t.Fatalf("bare cron typography:\n got %q\nwant %q", so, want)
	}
	code, so, se = run("cron", "list")
	if code != 0 || so != want {
		t.Fatalf("cron list typography exit=%d stderr=%q\n got %q", code, se, so)
	}
}

func TestCronCLICreateListPauseResumeRemove(t *testing.T) {
	home := cronHome(t)
	code, so, se := run("cron", "create", "30m", "ping the fixture inbox", "--name", "fixture-ping")
	if code != 0 {
		t.Fatalf("create exit %d stderr=%q stdout=%q", code, se, so)
	}
	if !strings.HasPrefix(so, "Created job: ") ||
		!strings.Contains(so, "  Name: fixture-ping\n  Schedule: every 30m\n") ||
		!strings.Contains(so, "  Next run: ") {
		t.Fatalf("create typography:\n%s", so)
	}
	id := strings.TrimSpace(strings.TrimPrefix(strings.SplitN(so, "\n", 2)[0], "Created job: "))
	if len(id) != 12 {
		t.Fatalf("id typography %q", id)
	}

	raw, err := os.ReadFile(filepath.Join(home, "cron", "jobs.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f cron.File
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Jobs) != 1 || f.Jobs[0].ID != id || f.Jobs[0].Name != "fixture-ping" || f.Jobs[0].Deliver != "local" {
		t.Fatalf("jobs.json %+v", f)
	}

	code, so, se = run("cron", "list")
	if code != 0 {
		t.Fatalf("list exit %d stderr=%q stdout=%q", code, se, so)
	}
	if !strings.Contains(so, "Scheduled Jobs (profile: default)") ||
		!strings.Contains(so, "  "+id+" [active]\n") ||
		!strings.Contains(so, "    Name:      fixture-ping\n") ||
		!strings.Contains(so, "    Schedule:  every 30m\n") ||
		!strings.Contains(so, "    Deliver:   local\n") {
		t.Fatalf("list typography:\n%s", so)
	}

	code, so, se = run("cron", "pause", "fixture-ping")
	if code != 0 || so != "Paused job: fixture-ping (fixture-ping)\n" {
		t.Fatalf("pause typography exit=%d stderr=%q stdout=%q", code, se, so)
	}
	code, so, se = run("cron", "list")
	if code != 0 || !strings.Contains(so, "[paused]") {
		t.Fatalf("list paused typography:\n%s", so)
	}

	code, so, se = run("cron", "resume", id)
	if code != 0 || !strings.HasPrefix(so, "Resumed job: fixture-ping ("+id+")\n") ||
		!strings.Contains(so, "  Next run: ") {
		t.Fatalf("resume typography exit=%d stderr=%q stdout=%q", code, se, so)
	}

	code, so, se = run("cron", "remove", id)
	if code != 0 || so != "Removed job: fixture-ping ("+id+")\n" {
		t.Fatalf("remove typography exit=%d stderr=%q stdout=%q", code, se, so)
	}
	code, so, se = run("cron", "list")
	if code != 0 || !strings.Contains(so, "No scheduled jobs in profile 'default'.") {
		t.Fatalf("list after remove:\n%s", so)
	}
}

func TestCronCLICreateRedLines(t *testing.T) {
	home := cronHome(t)
	code, so, se := run("cron", "create", "30m")
	if code != 1 || so != "Failed to create job: "+cron.EmptyPayloadError+"\n" {
		t.Fatalf("empty payload typography exit=%d stderr=%q stdout=%q", code, se, so)
	}

	code, so, se = run("cron", "create", "30m", "hi", "--script", "/tmp/p8a-cron-fixture.sh")
	if code != 1 || !strings.Contains(so, "Failed to create job:") ||
		!strings.Contains(so, "absolute paths are not allowed") ||
		!strings.Contains(so, "Scripts must be relative to") {
		t.Fatalf("abs script typography exit=%d stderr=%q stdout=%q", code, se, so)
	}

	code, so, se = run("cron", "create", "30m", "please hermes gateway restart")
	if code != 1 || !strings.Contains(so, cron.GatewayLifecycleBlockedMessage) {
		t.Fatalf("lifecycle typography exit=%d stderr=%q stdout=%q", code, se, so)
	}

	// --no-agent without script
	code, so, se = run("cron", "create", "30m", "hi", "--no-agent")
	if code != 1 || !strings.Contains(so, cron.NoAgentNeedsScript) {
		t.Fatalf("no-agent typography exit=%d stderr=%q stdout=%q", code, se, so)
	}

	// add alias
	code, so, se = run("cron", "add", "1h", "alias fixture", "--name", "via-add")
	if code != 0 || !strings.Contains(so, "Created job:") || !strings.Contains(so, "  Name: via-add\n") {
		t.Fatalf("add alias typography exit=%d stderr=%q stdout=%q", code, se, so)
	}

	code, so, se = run("cron", "pause", "missing-job")
	if code != 1 || so != "Failed to pause job: Job with ID or name 'missing-job' not found. Use cronjob(action='list') to inspect jobs.\n" {
		t.Fatalf("missing pause typography exit=%d stderr=%q stdout=%q", code, se, so)
	}

	// Help goldens are unchanged (argparse not touched).
	code, so, se = run("cron", "--help")
	if code != 0 || !strings.HasPrefix(so, "usage: hermes cron") {
		t.Fatalf("help broken exit=%d stderr=%q stdout=%q", code, se, so)
	}
	_ = home
}

func TestCronCLITickDoesNotFire(t *testing.T) {
	cronHome(t)
	code, so, se := run("cron", "create", "30m", "ping the fixture inbox", "--name", "fixture-ping")
	if code != 0 {
		t.Fatalf("create: %d %q %q", code, se, so)
	}
	code, so, se = run("cron", "tick")
	if code != 0 {
		t.Fatalf("tick exit %d stderr=%q stdout=%q", code, se, so)
	}
	if strings.Contains(so, "execution is not implemented") {
		// Due only if next_run_at is already in the past; a freshly created 30m job should not be due.
		t.Fatalf("fresh interval job unexpectedly due:\n%s", so)
	}
	if so != "Cron tick: no jobs due.\n" {
		t.Fatalf("tick typography:\n%q", so)
	}
}

func TestCronUnimplementedSubcommandsStayExit70(t *testing.T) {
	cronHome(t)
	for _, args := range [][]string{
		{"cron", "edit", "x"},
		{"cron", "run", "x"},
		{"cron", "status"},
		{"cron", "doctor"},
		{"cron", "runs"},
		{"cron", "incidents"},
		{"cron", "notepad", "x"},
		{"cron", "cancel", "x"},
	} {
		code, _, se := run(args...)
		if code != 70 || !strings.Contains(se, "not implemented yet") {
			t.Fatalf("%v: exit %d stderr=%q", args, code, se)
		}
	}
}
