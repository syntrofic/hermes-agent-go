package cron

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

// ManualResult distinguishes losing a claim from a failed execution.
type ManualResult struct {
	Job                Job
	ExecutionID        string
	Success, Cancelled bool
	Skipped, Error     string
}

func (s *Store) beginExecution(db *sql.DB, id, jobID, owner, source string, slot any) error {
	var started any
	if stamp, err := proc.ProcessStartTime(os.Getpid()); err == nil {
		started = int64(stamp)
	}
	now := s.nowISO()
	_, err := db.Exec("INSERT INTO executions(id,job_id,source,process_id,pid,process_started_at,status,claimed_at,started_at,progress_at,scheduled_instant) VALUES(?,?,?,?,?,?,'running',?,?,?,?)", id, jobID, source, owner, os.Getpid(), started, now, now, now, slot)
	return err
}

// refreshClaim renews the exact acquisition. A superseded worker must stop
// before writing another run's result or extending another owner's lease.
func (s *Store) refreshClaim(jobID, owner string, release bool) error {
	return s.RewriteJobsRaw(func(jobs []map[string]any) ([]map[string]any, error) {
		for _, j := range jobs {
			if j["id"] != jobID {
				continue
			}
			claim, _ := j["fire_claim"].(map[string]any)
			if claim["by"] != owner {
				break
			}
			if release {
				j["fire_claim"] = nil
			} else {
				claim["at"] = s.nowISO()
			}
			return jobs, nil
		}
		return nil, errors.New("cron fire claim lost")
	})
}

func (s *Store) runWithCancellation(parent context.Context, job Job, id, owner string, runner Runner) (RunResult, bool) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	path := s.cancelPath(id)
	done := make(chan struct{})
	watch := make(chan error, 1)
	go func() {
		tick := time.NewTicker(100 * time.Millisecond)
		refresh := time.NewTicker(FireClaimTTL / 3)
		defer tick.Stop()
		defer refresh.Stop()
		for {
			select {
			case <-done:
				watch <- nil
				return
			case <-ctx.Done():
				watch <- ctx.Err()
				return
			case <-tick.C:
				if _, err := os.Lstat(path); err == nil {
					cancel()
					watch <- context.Canceled
					return
				}
			case <-refresh.C:
				if err := s.refreshClaim(job.ID, owner, false); err != nil {
					cancel()
					watch <- err
					return
				}
			}
		}
	}()
	res, err := runner.Run(ctx, job)
	close(done)
	watchErr := <-watch
	if body, readErr := os.ReadFile(path); readErr == nil {
		reason := strings.TrimSpace(string(body))
		if reason == "" {
			reason = "cancelled on request (hermes cron cancel)"
		}
		return RunResult{Error: reason, ExitCode: 1}, true
	}
	if watchErr != nil {
		err = watchErr
	}
	if err != nil {
		res.Error = err.Error()
		res.ExitCode = 1
	}
	if res.ExitCode != 0 && res.Error == "" {
		res.Error = fmt.Sprintf("command exited with status %d", res.ExitCode)
	}
	return res, errors.Is(err, context.Canceled)
}

// RunManual executes synchronously, as a one-shot CLI has no session to own a
// background run. A future scheduled occurrence remains in place on every exit.
func (s *Store) RunManual(ctx context.Context, ref, extra string, runner Runner) (ManualResult, error) {
	job, err := s.Resolve(ref)
	if err != nil {
		return ManualResult{}, err
	}
	return s.runLocal(ctx, job, extra, runner, nil, false)
}

// Trigger acquires the same live claim as an ordinary tick. A paused job is
// re-enabled only by the winning caller and never before acquiring the claim.
func (s *Store) Trigger(ctx context.Context, id string, runner Runner) (ManualResult, error) {
	job, err := s.Get(id)
	if err != nil {
		return ManualResult{}, err
	}
	return s.runLocal(ctx, job, "", runner, nil, !job.Enabled || job.State == "paused")
}

// scheduled is nil for an explicit manual run. A tick must still own the
// scanned due slot and pass the gateway gate when the claim is acquired.
func (s *Store) runLocal(ctx context.Context, job Job, extra string, runner Runner, scheduled *dispatch, force bool) (ManualResult, error) {
	out := ManualResult{Job: job}
	if !safeComponent(job.ID) {
		return out, fmt.Errorf("Invalid cron job id for output path: %q", job.ID)
	}
	if extra != "" {
		if err := CheckGatewayLifecycle(extra, "", s.Home); err != nil {
			return out, err
		}
	}
	if !force && (!IsRunnable(job) || asString(job.PausedAt) != "") {
		out.Skipped = NotRunnableError
		return out, nil
	}
	if job.Deliver != "" && job.Deliver != "local" {
		return out, errors.New("This job needs a gateway delivery adapter. The local runner cannot deliver to " + job.Deliver + ".")
	}
	db, err := s.openLedgerDB("executions.db", 30000, true, initExecutions)
	if err != nil {
		return out, err
	}
	defer db.Close()
	if live, err := liveExecution(db, job.ID); err != nil {
		return out, err
	} else if live != nil {
		out.Skipped = "Job is already running (a scheduler tick or another manual run is executing it); not started again."
		return out, nil
	}
	started := s.now()
	opt := ClaimOpts{Manual: scheduled == nil, Now: started, Force: force}
	source := "manual"
	var slot any
	if scheduled != nil {
		source = "builtin"
		if scheduled.admitted != nil {
			source = "chronos"
		}
		opt.due = scheduled
		slot = scheduled.slot
	}
	claimed, won, err := s.ClaimJobForFire(job.ID, opt)
	if err != nil {
		return out, err
	}
	if !won {
		out.Skipped = "Job is already being fired by the scheduler; not run again."
		return out, nil
	}
	owner := fireClaimOwner(claimed.FireClaim)
	id := uuid.NewString()
	if scheduled != nil && scheduled.missed > 0 {
		if err := s.recordMissed(db, job.ID, *scheduled); err != nil {
			return out, errors.Join(err, s.refreshClaim(job.ID, owner, true))
		}
	}
	if err := s.beginExecution(db, id, job.ID, owner, source, slot); err != nil {
		return out, errors.Join(err, s.refreshClaim(job.ID, owner, true))
	}
	out.ExecutionID = id
	if scheduled != nil && scheduled.admitted != nil {
		scheduled.admitted()
	}
	defer os.Remove(s.cancelPath(id))
	if runner == nil {
		runner = DefaultRunner{Home: s.Home}
	}
	if extra != "" {
		claimed.Prompt += "\n\n" + extra
	}
	res, cancelled := s.runWithCancellation(ctx, claimed, id, owner, runner)
	finished := s.now()
	if !cancelled {
		doc := FormatOutputDoc(claimed, res, started, finished)
		if _, err := s.WriteRunOutput(job.ID, doc, finished); err != nil {
			res.Error = err.Error()
			res.ExitCode = 1
		}
	}
	out.Success, out.Cancelled, out.Error = res.ExitCode == 0 && res.Error == "" && !cancelled, cancelled, res.Error
	status, mark := "completed", "ok"
	if cancelled {
		status, mark = "cancelled", "cancelled"
	} else if !out.Success {
		status, mark = "failed", "error"
	}
	ok, markErr := s.MarkJobRun(job.ID, MarkOpts{Success: out.Success, Error: res.Error, Status: mark, ExpectedFireOwner: owner, ExecutionID: id, Now: finished})
	if !ok && markErr == nil {
		markErr = errors.New("cron fire claim lost")
	}
	if markErr != nil {
		status = "failed"
		out.Error = markErr.Error()
	}
	_, ledgerErr := db.Exec("UPDATE executions SET status=?,finished_at=?,error=? WHERE id=? AND process_id=?", status, formatPreciseISO(finished), optionalText(out.Error), id, owner)
	if err := errors.Join(markErr, ledgerErr); err != nil {
		return out, err
	}
	out.Job, err = s.Get(job.ID)
	return out, err
}
