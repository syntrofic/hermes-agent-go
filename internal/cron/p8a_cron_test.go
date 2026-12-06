package cron

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	home := t.TempDir()
	pinned := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC) // Monday
	s := NewStore(home)
	s.Location = time.UTC
	s.Now = func() time.Time { return pinned }
	return s
}

func TestParseDurationAndSchedule(t *testing.T) {
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

	mins, err := ParseDuration("30m")
	if err != nil || mins != 30 {
		t.Fatalf("30m: %d %v", mins, err)
	}
	if mins, err = ParseDuration("2h"); err != nil || mins != 120 {
		t.Fatalf("2h: %d %v", mins, err)
	}
	if mins, err = ParseDuration("hour"); err != nil || mins != 60 {
		t.Fatalf("hour: %d %v", mins, err)
	}

	s, err := ParseSchedule("30m", now, time.UTC)
	if err != nil || s.Kind != "interval" || s.Minutes != 30 || s.Display != "every 30m" {
		t.Fatalf("interval 30m: %+v %v", s, err)
	}
	s, err = ParseSchedule("every 2h", now, time.UTC)
	if err != nil || s.Kind != "interval" || s.Minutes != 120 {
		t.Fatalf("every 2h: %+v %v", s, err)
	}
	s, err = ParseSchedule("in 30m", now, time.UTC)
	if err != nil || s.Kind != "once" || s.Display != "once in 30m" {
		t.Fatalf("in 30m: %+v %v", s, err)
	}
	if !strings.HasPrefix(s.RunAt, "2026-06-15T12:30:00") {
		t.Fatalf("in 30m run_at=%s", s.RunAt)
	}

	s, err = ParseSchedule("every monday 9am", now, time.UTC)
	if err != nil || s.Kind != "cron" || s.Expr != "0 9 * * 1" || s.Display != "every monday 9am" {
		t.Fatalf("weekday: %+v %v", s, err)
	}
	s, err = ParseSchedule("weekdays at 9am", now, time.UTC)
	if err != nil || s.Expr != "0 9 * * 1-5" {
		t.Fatalf("weekdays: %+v %v", s, err)
	}
	s, err = ParseSchedule("0 9 * * *", now, time.UTC)
	if err != nil || s.Kind != "cron" || s.Expr != "0 9 * * *" {
		t.Fatalf("cron: %+v %v", s, err)
	}
	s, err = ParseSchedule("2026-06-20T14:00:00", now, time.UTC)
	if err != nil || s.Kind != "once" || s.Display != "once at 2026-06-20 14:00" {
		t.Fatalf("timestamp: %+v %v", s, err)
	}

	_, err = ParseSchedule("not-a-schedule", now, time.UTC)
	if err == nil || !strings.Contains(err.Error(), "Invalid schedule 'not-a-schedule'. Use:") ||
		!strings.Contains(err.Error(), "One-shot delay: 'in 30m', 'in 2h' (fires once)") {
		t.Fatalf("invalid typography: %v", err)
	}
	_, err = ParseDuration("abc")
	if err == nil || !strings.Contains(err.Error(), "Invalid duration: 'abc'. Use format like '30m', '2h', '1d', or a bare unit like 'hour' (defaults to 1).") {
		t.Fatalf("duration typography: %v", err)
	}
}

func TestNextRunPinnedClock(t *testing.T) {
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

	s, _ := ParseSchedule("30m", now, time.UTC)
	next, past := NextRun(s, now, time.UTC)
	if past || next != "2026-06-15T12:30:00+00:00" {
		t.Fatalf("interval next=%s past=%v", next, past)
	}

	s, _ = ParseSchedule("0 9 * * *", now, time.UTC)
	next, past = NextRun(s, now, time.UTC)
	// 12:00 Monday; next 09:00 is Tuesday 16th.
	if past || next != "2026-06-16T09:00:00+00:00" {
		t.Fatalf("cron next=%s past=%v", next, past)
	}

	s, _ = ParseSchedule("every monday 9am", now, time.UTC)
	next, past = NextRun(s, now, time.UTC)
	if past || next != "2026-06-22T09:00:00+00:00" {
		t.Fatalf("monday 9am from Mon 12:00 next=%s", next)
	}

	early := time.Date(2026, 6, 15, 8, 0, 0, 0, time.UTC)
	next, past = NextRun(s, early, time.UTC)
	if past || next != "2026-06-15T09:00:00+00:00" {
		t.Fatalf("monday 9am from Mon 08:00 next=%s", next)
	}

	s, err := ParseSchedule("2026-06-15T11:59:00+00:00", now, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	next, past = NextRun(s, now, time.UTC)
	if past || next != "2026-06-15T11:59:00+00:00" {
		t.Fatalf("oneshot within 120s grace next=%s past=%v", next, past)
	}

	s, _ = ParseSchedule("2026-06-15T11:00:00+00:00", now, time.UTC)
	next, past = NextRun(s, now, time.UTC)
	if !past || next != "" {
		t.Fatalf("oneshot past grace next=%s past=%v", next, past)
	}
}

func TestCreateListPauseResumeRemovePersistence(t *testing.T) {
	s := testStore(t)
	job, err := s.Create(CreateOpts{Prompt: "ping the fixture inbox", Name: "fixture-ping", Schedule: "30m"})
	if err != nil {
		t.Fatal(err)
	}
	if len(job.ID) != 12 {
		t.Fatalf("id len %q", job.ID)
	}
	if job.Name != "fixture-ping" || job.ScheduleDisplay != "every 30m" || !job.Enabled || job.State != "scheduled" {
		t.Fatalf("created %+v", job)
	}
	if JobNextRun(job) != "2026-06-15T12:30:00+00:00" {
		t.Fatalf("next %v", job.NextRunAt)
	}
	if job.Deliver != "local" || job.Repeat.Times != nil || job.Repeat.Completed != 0 {
		t.Fatalf("deliver/repeat %+v %+v", job.Deliver, job.Repeat)
	}

	path := s.JobsPath()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var f File
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Jobs) != 1 || f.Jobs[0].ID != job.ID || f.UpdatedAt == "" {
		t.Fatalf("jobs.json %+v", f)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("jobs.json mode %o", fi.Mode().Perm())
	}

	list, err := s.List()
	if err != nil || len(list) != 1 {
		t.Fatalf("list: %v %v", list, err)
	}

	got, err := s.Resolve("fixture-ping")
	if err != nil || got.ID != job.ID {
		t.Fatalf("resolve name: %+v %v", got, err)
	}
	got, err = s.Resolve(job.ID)
	if err != nil || got.Name != "fixture-ping" {
		t.Fatalf("resolve id: %+v %v", got, err)
	}

	paused, err := s.Pause(job.ID)
	if err != nil || paused.Enabled || paused.State != "paused" {
		t.Fatalf("pause %+v %v", paused, err)
	}

	// Recurring past next_run_at must survive resume (not re-anchored).
	_, err = s.update(job.ID, func(j *Job) error {
		j.NextRunAt = "2026-06-15T11:00:00+00:00"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	resumed, err := s.Resume(job.ID)
	if err != nil || !resumed.Enabled || resumed.State != "scheduled" {
		t.Fatalf("resume %+v %v", resumed, err)
	}
	if JobNextRun(resumed) != "2026-06-15T11:00:00+00:00" {
		t.Fatalf("resume re-anchored next=%s", JobNextRun(resumed))
	}

	removed, err := s.Remove("fixture-ping")
	if err != nil || removed.ID != job.ID {
		t.Fatalf("remove %+v %v", removed, err)
	}
	list, err = s.List()
	if err != nil || len(list) != 0 {
		t.Fatalf("after remove: %+v %v", list, err)
	}
}

func TestCreateRedLines(t *testing.T) {
	s := testStore(t)
	_, err := s.Create(CreateOpts{Schedule: "30m"})
	if err == nil || err.Error() != EmptyPayloadError {
		t.Fatalf("empty payload typography: %v", err)
	}
	_, err = s.Create(CreateOpts{Prompt: "hi", NoAgent: true, Schedule: "30m"})
	if err == nil || err.Error() != NoAgentNeedsScript {
		t.Fatalf("no-agent typography: %v", err)
	}
	_, err = s.Create(CreateOpts{
		Prompt: "hi", Schedule: "30m",
		MonitorScript: "a.sh", MonitorURL: "https://example.invalid/status",
	})
	if err == nil || !strings.Contains(err.Error(), "mutually exclusive") {
		t.Fatalf("monitor exclusive: %v", err)
	}
	_, err = s.Create(CreateOpts{Prompt: "hi", Schedule: "30m", NoAgent: true, MonitorURL: "https://example.invalid/status", Script: "a.sh"})
	if err == nil || !strings.Contains(err.Error(), "only valid with an agent run") {
		t.Fatalf("monitor no-agent: %v", err)
	}

	// Absolute / ~ / traversal / missing script.
	for _, tc := range []struct{ path, needle string }{
		{"/tmp/p8a-cron-fixture.sh", "absolute paths are not allowed"},
		{"~/scripts/p8a.sh", "home-directory shortcuts (~) are not allowed"},
		{"../outside.sh", "parent-directory traversal is not allowed"},
		{"missing.sh", "script file does not exist"},
	} {
		_, err = s.Create(CreateOpts{Prompt: "hi", Schedule: "30m", Script: tc.path})
		if err == nil || !strings.Contains(err.Error(), tc.needle) || !strings.Contains(err.Error(), "Scripts must be relative to") || !strings.Contains(err.Error(), "/scripts/") {
			t.Fatalf("script %q typography: %v", tc.path, err)
		}
	}

	// Relative script that exists is accepted; one that is a directory is not.
	scripts := filepath.Join(s.Home, "scripts")
	if err := os.MkdirAll(scripts, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scripts, "ok.sh"), []byte("#!/bin/sh\necho fixture\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(scripts, "not-a-file"), 0o755); err != nil {
		t.Fatal(err)
	}
	job, err := s.Create(CreateOpts{Prompt: "hi", Schedule: "30m", Script: "ok.sh"})
	if err != nil || JobScript(job) != "ok.sh" {
		t.Fatalf("good script: %+v %v", job, err)
	}
	_, err = s.Create(CreateOpts{Prompt: "hi", Schedule: "30m", Script: "not-a-file"})
	if err == nil || !strings.Contains(err.Error(), "script path is not a regular file") {
		t.Fatalf("dir script typography: %v", err)
	}

	// workdir: relative rejected; missing rejected; existing absolute accepted.
	_, err = s.Create(CreateOpts{Prompt: "hi", Schedule: "30m", Workdir: "relative"})
	if err == nil || !strings.Contains(err.Error(), "must be an absolute path") {
		t.Fatalf("relative workdir: %v", err)
	}
	_, err = s.Create(CreateOpts{Prompt: "hi", Schedule: "30m", Workdir: filepath.Join(s.Home, "missing-wd")})
	if err == nil || !strings.Contains(err.Error(), "directory does not exist") {
		t.Fatalf("missing workdir: %v", err)
	}
	wd := filepath.Join(s.Home, "wd")
	if err := os.Mkdir(wd, 0o755); err != nil {
		t.Fatal(err)
	}
	job, err = s.Create(CreateOpts{Prompt: "hi", Schedule: "1h", Workdir: wd})
	if err != nil || JobWorkdir(job) != wd {
		t.Fatalf("workdir: %+v %v", job, err)
	}

	// grace_minutes only on cron kind
	g := 15
	_, err = s.Create(CreateOpts{Prompt: "hi", Schedule: "30m", GraceMinutes: &g})
	if err == nil || !strings.Contains(err.Error(), "only valid for cron jobs") {
		t.Fatalf("grace interval: %v", err)
	}
	job, err = s.Create(CreateOpts{Prompt: "hi", Schedule: "0 9 * * *", GraceMinutes: &g})
	if err != nil || job.GraceMinutes != 15 {
		t.Fatalf("grace cron: %+v %v", job, err)
	}

	// past oneshot beyond 120s
	_, err = s.Create(CreateOpts{Prompt: "hi", Schedule: "2026-06-15T11:00:00+00:00"})
	if err == nil || !strings.Contains(err.Error(), "more than 120s in the past and cannot be scheduled") {
		t.Fatalf("past oneshot typography: %v", err)
	}
}

func TestGatewayLifecycleGuard(t *testing.T) {
	s := testStore(t)
	_, err := s.Create(CreateOpts{Prompt: "please hermes gateway restart now", Schedule: "30m"})
	if err == nil || err.Error() != GatewayLifecycleBlockedMessage {
		t.Fatalf("gateway typography: %v", err)
	}
	_, err = s.Create(CreateOpts{Prompt: "systemctl restart hermes-gateway", Schedule: "30m"})
	if err == nil || err.Error() != GatewayLifecycleBlockedMessage {
		t.Fatalf("systemctl typography: %v", err)
	}
	_, err = s.Create(CreateOpts{Prompt: "pkill python3", Schedule: "30m"})
	if err == nil || err.Error() != HostInterpreterKillMessage {
		t.Fatalf("interpreter typography: %v", err)
	}
	// Path-shaped prose must not trip Branch A lookbehind.
	job, err := s.Create(CreateOpts{Prompt: "see /docs/hermes gateway restart-notes.md for operators", Schedule: "30m"})
	if err != nil {
		t.Fatalf("lookbehind prose blocked: %v", err)
	}
	_ = job

	scripts := filepath.Join(s.Home, "scripts")
	if err := os.MkdirAll(scripts, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scripts, "bad.sh"), []byte("#!/bin/sh\nhermes gateway stop\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err = s.Create(CreateOpts{Prompt: "run the helper", Schedule: "30m", Script: "bad.sh"})
	if err == nil || err.Error() != GatewayLifecycleBlockedMessage {
		t.Fatalf("script body typography: %v", err)
	}
}

func TestListTypographyAndFilters(t *testing.T) {
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	s := testStore(t)
	empty := FormatList(nil, "default", false, now)
	wantEmpty := "No scheduled jobs in profile 'default'.\nCreate one with 'hermes cron create ...' or the /cron command in chat.\n"
	if empty != wantEmpty {
		t.Fatalf("empty list typography:\n got %q\nwant %q", empty, wantEmpty)
	}

	job, err := s.Create(CreateOpts{Prompt: "ping the fixture inbox", Name: "fixture-ping", Schedule: "30m"})
	if err != nil {
		t.Fatal(err)
	}
	out := FormatList([]Job{job}, "default", false, now)
	if !strings.HasPrefix(out, "\n┌") || !strings.Contains(out, "Scheduled Jobs (profile: default)") {
		t.Fatalf("banner typography:\n%s", out)
	}
	if !strings.Contains(out, "  "+job.ID+" [active]\n") {
		t.Fatalf("badge typography:\n%s", out)
	}
	if !strings.Contains(out, "    Name:      fixture-ping\n") ||
		!strings.Contains(out, "    Schedule:  every 30m\n") ||
		!strings.Contains(out, "    Repeat:    ∞\n") ||
		!strings.Contains(out, "    Next run:  2026-06-15T12:30:00+00:00\n") ||
		!strings.Contains(out, "    Deliver:   local\n") {
		t.Fatalf("rows typography:\n%s", out)
	}

	paused, err := s.Pause(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	out = FormatList([]Job{paused}, "default", false, now)
	if !strings.Contains(out, "[paused]") {
		t.Fatalf("paused badge:\n%s", out)
	}

	// Disabled (not paused) is hidden unless --all.
	disabled := paused
	disabled.State = "disabled"
	disabled.PausedAt = nil
	hidden := FormatList([]Job{disabled}, "default", false, now)
	if hidden != wantEmpty {
		t.Fatalf("disabled hidden without --all:\n%s", hidden)
	}
	shown := FormatList([]Job{disabled}, "default", true, now)
	if !strings.Contains(shown, "[disabled]") {
		t.Fatalf("--all typography:\n%s", shown)
	}

	createOut := FormatCreate(job)
	if !strings.HasPrefix(createOut, "Created job: "+job.ID+"\n") ||
		!strings.Contains(createOut, "  Name: fixture-ping\n  Schedule: every 30m\n") ||
		!strings.Contains(createOut, "  Next run: 2026-06-15T12:30:00+00:00\n") {
		t.Fatalf("create typography:\n%s", createOut)
	}
}

func TestTickDueScanDoesNotAdvanceOrFire(t *testing.T) {
	s := testStore(t)
	job, err := s.Create(CreateOpts{Prompt: "ping the fixture inbox", Name: "fixture-ping", Schedule: "30m"})
	if err != nil {
		t.Fatal(err)
	}
	before := JobNextRun(job)

	// At create time (12:00) next is 12:30 — not due.
	rep, err := s.Tick(time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC))
	if err != nil || len(rep.Due) != 0 {
		t.Fatalf("not due yet: %+v %v", rep, err)
	}

	dueAt := time.Date(2026, 6, 15, 12, 30, 0, 0, time.UTC)
	rep, err = s.Tick(dueAt)
	if err != nil || len(rep.Due) != 1 || rep.Due[0].ID != job.ID {
		t.Fatalf("due: %+v %v", rep, err)
	}
	text := FormatTick(rep)
	if !strings.Contains(text, "1 job(s) due") || !strings.Contains(text, "scan-only") ||
		!strings.Contains(text, job.ID) {
		t.Fatalf("tick typography:\n%s", text)
	}

	// Persistence unchanged (not fired, not advanced).
	got, err := s.Get(job.ID)
	if err != nil || JobNextRun(got) != before {
		t.Fatalf("tick mutated job: %+v %v", got, err)
	}
	if got.LastStatus != nil || JobNextRun(got) != before {
		t.Fatalf("tick must not advance next_run_at: %v -> %v status %v", before, JobNextRun(got), got.LastStatus)
	}

	// Paused jobs are not due.
	if _, err := s.Pause(job.ID); err != nil {
		t.Fatal(err)
	}
	rep, err = s.Tick(dueAt)
	if err != nil || len(rep.Due) != 0 {
		t.Fatalf("paused still due: %+v %v", rep, err)
	}
}

func TestAmbiguousNameAndMissingTypography(t *testing.T) {
	s := testStore(t)
	a, err := s.Create(CreateOpts{Prompt: "one", Name: "dup", Schedule: "30m"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Create(CreateOpts{Prompt: "two", Name: "dup", Schedule: "1h"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Resolve("dup")
	if err == nil || !strings.Contains(err.Error(), "Job name 'dup' is ambiguous — matches 2 jobs:") ||
		!strings.Contains(err.Error(), a.ID) || !strings.Contains(err.Error(), b.ID) ||
		!strings.Contains(err.Error(), "Use the job ID instead.") {
		t.Fatalf("ambiguous typography: %v", err)
	}
	_, err = s.Resolve("no-such-job")
	if err == nil || err.Error() != "Job with ID or name 'no-such-job' not found. Use cronjob(action='list') to inspect jobs." {
		t.Fatalf("missing typography: %v", err)
	}
}

func TestActiveProfileName(t *testing.T) {
	if got := ActiveProfileName("/tmp/hermes-home"); got != "default" {
		t.Fatalf("default profile: %s", got)
	}
	if got := ActiveProfileName("/tmp/root/profiles/work"); got != "work" {
		t.Fatalf("named profile: %s", got)
	}
}

func TestNoSystemCrontabInstall(t *testing.T) {
	// Guard against a regression that writes a user crontab from this package.
	root := t.TempDir()
	s := NewStore(root)
	s.Location = time.UTC
	s.Now = func() time.Time { return time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC) }
	if _, err := s.Create(CreateOpts{Prompt: "hi", Schedule: "30m"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Tick(s.Now()); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"crontab", "cron.d", "launchd", "systemd"} {
		if _, err := os.Stat(filepath.Join(root, name)); err == nil {
			t.Fatalf("unexpected %s install artifact under Hermes home", name)
		}
	}
}
