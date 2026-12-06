package cron

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeRunner struct {
	calls int
	out   string
}

func (f *fakeRunner) Run(ctx context.Context, job Job) (RunResult, error) {
	f.calls++
	return RunResult{Output: f.out + job.ID, ExitCode: 0}, nil
}

func TestTickStillScanOnly(t *testing.T) {
	s := testStore(t)
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	j, err := s.Create(CreateOpts{Prompt: "hello", Schedule: "every 1h", Now: now.Add(-2 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	before := JobNextRun(j)
	rep, err := s.Tick(now)
	if err != nil || len(rep.Due) != 1 {
		t.Fatalf("%+v %v", rep, err)
	}
	got, _ := s.Get(j.ID)
	if JobNextRun(got) != before {
		t.Fatalf("Tick must not advance: %v -> %v", before, JobNextRun(got))
	}
	if !strings.Contains(FormatTick(rep), "scan-only") {
		t.Fatalf("format: %s", FormatTick(rep))
	}
}

func TestTickExecAdvancesRecurringBeforeRun(t *testing.T) {
	s := testStore(t)
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	j, err := s.Create(CreateOpts{Prompt: "p", Schedule: "every 1h", Now: now.Add(-2 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	before := JobNextRun(j)
	fr := &fakeRunner{out: "ok-"}
	rep, err := s.TickExec(context.Background(), TickExecOpts{Now: now, Runner: fr})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Fired) != 1 || fr.calls != 1 {
		t.Fatalf("fired=%+v calls=%d", rep.Fired, fr.calls)
	}
	got, _ := s.Get(j.ID)
	after := JobNextRun(got)
	if after == "" || after == before {
		t.Fatalf("recurring must advance before/during fire: before=%s after=%s", before, after)
	}
	if got.FireClaim != nil {
		t.Fatalf("claim must be cleared: %+v", got.FireClaim)
	}
	if rep.Fired[0].OutputPath == "" {
		t.Fatal("expected output path")
	}
	if _, err := os.Stat(rep.Fired[0].OutputPath); err != nil {
		t.Fatal(err)
	}
}

func TestTickExecOneshotCompletesRetained(t *testing.T) {
	s := testStore(t)
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	j, err := s.Create(CreateOpts{Prompt: "once", Schedule: "in 1m", Now: now.Add(-2 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	fr := &fakeRunner{out: "done-"}
	rep, err := s.TickExec(context.Background(), TickExecOpts{Now: now, Runner: fr})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Fired) != 1 {
		t.Fatalf("fired=%d", len(rep.Fired))
	}
	got, err := s.Get(j.ID)
	if err != nil {
		t.Fatal(err) // must remain in jobs.json
	}
	if got.State != "completed" || got.Enabled {
		t.Fatalf("oneshot state=%s enabled=%v", got.State, got.Enabled)
	}
	if JobNextRun(got) != "" {
		t.Fatalf("oneshot next_run_at should clear: %v", got.NextRunAt)
	}
}

func TestTickExecSkipsQueuedExtraFireAdvance(t *testing.T) {
	s := testStore(t)
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	j, err := s.Create(CreateOpts{Prompt: "p", Schedule: "every 1h", Now: now.Add(-2 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	pending := JobNextRun(j)
	// Simulate trigger_job: next_run_at=now stamp, restore holds pending slot
	f, _ := s.Load()
	for i := range f.Jobs {
		if f.Jobs[i].ID == j.ID {
			f.Jobs[i].ManualRunAt = formatISO(now.UTC())
			f.Jobs[i].NextRunAt = formatISO(now.UTC())
			f.Jobs[i].ManualRunRestoreAt = pending
		}
	}
	if err := s.Save(f); err != nil {
		t.Fatal(err)
	}
	n, err := s.AdvanceNextRuns([]string{j.ID}, now)
	if err != nil || n != 0 {
		t.Fatalf("queued extra fire must not advance: n=%d err=%v", n, err)
	}
	got, _ := s.Get(j.ID)
	if JobNextRun(got) != formatISO(now.UTC()) {
		t.Fatalf("next_run_at mutated: %v", got.NextRunAt)
	}
	if asString(got.ManualRunRestoreAt) != pending {
		t.Fatalf("restore slot lost: %v", got.ManualRunRestoreAt)
	}
}

func TestWithJobsLockCreatesLockFile(t *testing.T) {
	s := testStore(t)
	err := s.WithJobsLock(func() error {
		_, err := os.Stat(s.JobsLockPath())
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(s.JobsLockPath()) != ".jobs.lock" {
		t.Fatalf("lock path %s", s.JobsLockPath())
	}
}

func TestTickExecMaxFiresIsTestKnob(t *testing.T) {
	s := testStore(t)
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	for i := 0; i < 3; i++ {
		_, err := s.Create(CreateOpts{Prompt: "p", Schedule: "every 1h", Name: "j", Now: now.Add(-2 * time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
	}
	fr := &fakeRunner{out: "x"}
	rep, err := s.TickExec(context.Background(), TickExecOpts{Now: now, Runner: fr, MaxFires: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Fired) != 1 || len(rep.DueLeft) != 2 {
		t.Fatalf("fired=%d left=%d", len(rep.Fired), len(rep.DueLeft))
	}
}

func TestDefaultRunnerScript(t *testing.T) {
	s := testStore(t)
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	scripts := filepath.Join(s.Home, "scripts")
	if err := os.MkdirAll(scripts, 0o755); err != nil {
		t.Fatal(err)
	}
	scriptRel := "tick_echo.sh"
	if err := os.WriteFile(filepath.Join(scripts, scriptRel), []byte("#!/bin/bash\necho TESTONLY-cron-script\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	j, err := s.Create(CreateOpts{
		Script: scriptRel, Schedule: "in 1m", NoAgent: true, Now: now.Add(-2 * time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	rep, err := s.TickExec(context.Background(), TickExecOpts{Now: now, Runner: DefaultRunner{Home: s.Home}})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Fired) != 1 {
		t.Fatalf("fired=%d err=%v", len(rep.Fired), rep)
	}
	if !strings.Contains(rep.Fired[0].Result.Output, "TESTONLY-cron-script") {
		t.Fatalf("output=%q err=%q", rep.Fired[0].Result.Output, rep.Fired[0].Result.Error)
	}
	got, _ := s.Get(j.ID)
	if got.State != "completed" {
		t.Fatalf("state=%s", got.State)
	}
}
