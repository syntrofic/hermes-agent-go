package cron

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type blockingCronRunner struct{ started chan struct{} }

func (r blockingCronRunner) Run(ctx context.Context, job Job) (RunResult, error) {
	close(r.started)
	<-ctx.Done()
	return RunResult{}, ctx.Err()
}

func TestManualRunCancelPreservesNextRun(t *testing.T) {
	s := NewStore(t.TempDir())
	job, err := s.Create(CreateOpts{Name: "one", Prompt: "test", Schedule: "in 30m"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r := blockingCronRunner{started: make(chan struct{})}
	done := make(chan ManualResult, 1)
	failed := make(chan error, 1)
	go func() {
		out, err := s.RunManual(ctx, job.ID, "", r)
		if err != nil {
			failed <- err
			return
		}
		done <- out
	}()
	select {
	case <-r.started:
	case err := <-failed:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal("manual run did not start")
	}
	if duplicate, err := s.RunManual(ctx, job.ID, "", r); err != nil || !strings.Contains(duplicate.Skipped, "already running") {
		t.Fatalf("duplicate: %v %v", duplicate, err)
	}
	rec, err := s.CancelRun(job.ID, "stop this execution")
	if err != nil || rec == nil || rec.PID != os.Getpid() {
		t.Fatalf("cancel %+v %v", rec, err)
	}
	select {
	case err := <-failed:
		t.Fatal(err)
	case res := <-done:
		if !res.Cancelled || res.ExecutionID != rec.ExecutionID || res.Error != "stop this execution" {
			t.Fatalf("run result %+v", res)
		}
		if res.Job.NextRunAt != job.NextRunAt || !res.Job.Enabled || res.Job.FireClaim != nil || res.Job.Repeat.Completed != 0 {
			t.Fatalf("changed schedule: %+v", res.Job)
		}
	case <-ctx.Done():
		t.Fatal("job did not stop")
	}
	rows, err := s.ListExecutions(&job.ID, 10)
	if err != nil || len(rows) != 1 || rows[0]["status"] != "cancelled" || rows[0]["error"] != "stop this execution" {
		t.Fatalf("rows=%v err=%v", rows, err)
	}
	if rec, err := s.CancelRun(job.ID, "again"); err != nil || rec != nil {
		t.Fatalf("repeat cancel: %v %v", rec, err)
	}
}

func TestCancellationFirstReasonWins(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run.cancel")
	for _, reason := range []string{"first", "second"} {
		if err := publishCancel(path, reason); err != nil {
			t.Fatal(err)
		}
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "first" {
		t.Fatalf("got %q %v", b, err)
	}
}

func TestManualScriptFence(t *testing.T) {
	s := NewStore(t.TempDir())
	if _, err := s.WriteRunOutput("../outside", "must not escape", time.Now()); err == nil {
		t.Fatal("unsafe job id accepted")
	}
	dir := filepath.Join(s.Home, "scripts")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(s.Home, "outside.sh")
	if err := os.WriteFile(target, []byte("echo unsafe"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "unsafe.sh")); err != nil {
		t.Fatal(err)
	}
	_, err := (DefaultRunner{Home: s.Home}).Run(context.Background(), Job{Script: "unsafe.sh", NoAgent: true})
	if err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("symlink escaped script root: %v", err)
	}
}
