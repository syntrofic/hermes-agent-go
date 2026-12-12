package cron

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/estop"
)

// TickExecOpts configures TickExec.
type TickExecOpts struct {
	Now      time.Time
	Runner   Runner
	Delivery Delivery // nil → local no-op
	// MaxFires caps how many due jobs this TickExec processes. 0 = all due
	// (test knob only — does NOT replace official _resolve_max_parallel_workers).
	MaxFires int
	// ParallelWorkers mirrors HERMES_CRON_MAX_PARALLEL / cron.max_parallel_jobs.
	// 0 = look up env/config; <0 = unbounded serial-safe sequential for now.
	// This port runs due jobs sequentially; the value is recorded for parity.
	ParallelWorkers int
}

// TickExecReport is the outcome of one TickExec.
type TickExecReport struct {
	Now              time.Time
	Fired            []FireRecord
	Skipped          []Job
	DroppedRecurring []Job // advance failed → dropped for at-most-once
	DueLeft          []Job // due but not taken (MaxFires)
	Advanced         int
	ParallelWorkers  int
}

// TickExec is the real tick path (official scheduler_tick._tick_admitted subset):
//
//  1. Under WithJobsLock housekeeping is implied by AdvanceNextRuns / Claim.
//  2. Scan due jobs (same as Tick).
//  3. Advance recurring next_run_at BEFORE any run; on advance save failure,
//     drop those recurring jobs (never double-fire).
//  4. For each due job: ClaimJobForFire → Runner → WriteRunOutput → Delivery → MarkJobRun.
//
// Store.Tick remains scan-only for status/doctor.
func (s *Store) TickExec(ctx context.Context, opt TickExecOpts) (TickExecReport, error) {
	now := opt.Now
	if now.IsZero() {
		now = s.now()
	}
	rep := TickExecReport{Now: now}
	if estop.Engaged(s.Home) {
		return rep, nil
	}
	runner := opt.Runner
	if runner == nil {
		runner = DefaultRunner{Home: s.Home}
	}
	rep.ParallelWorkers = resolveMaxParallelWorkers(opt.ParallelWorkers)

	scan, err := s.Tick(now)
	if err != nil {
		return rep, err
	}
	rep.Skipped = scan.Skipped
	due := scan.Due
	if len(due) == 0 {
		return rep, nil
	}

	ids := make([]string, 0, len(due))
	for _, j := range due {
		ids = append(ids, j.ID)
	}
	advanced, err := s.AdvanceNextRuns(ids, now)
	if err != nil {
		// At-most-once: drop recurring; keep oneshots.
		var kept []Job
		for _, j := range due {
			if IsRecurring(j) {
				rep.DroppedRecurring = append(rep.DroppedRecurring, j)
			} else {
				kept = append(kept, j)
			}
		}
		due = kept
	} else {
		rep.Advanced = advanced
	}
	if len(due) == 0 {
		return rep, nil
	}

	if opt.MaxFires > 0 && len(due) > opt.MaxFires {
		rep.DueLeft = due[opt.MaxFires:]
		due = due[:opt.MaxFires]
	}

	for _, job := range due {
		select {
		case <-ctx.Done():
			return rep, ctx.Err()
		default:
		}
		claimed, won, err := s.ClaimJobForFire(job.ID, ClaimOpts{Now: now})
		if err != nil {
			return rep, err
		}
		if !won {
			continue
		}
		owner := fireClaimOwner(claimed.FireClaim)
		started := s.now()
		if !opt.Now.IsZero() {
			started = now
		}
		res, runErr := runner.Run(ctx, claimed)
		if runErr != nil && res.Error == "" {
			res.Error = runErr.Error()
			if res.ExitCode == 0 {
				res.ExitCode = 1
			}
		}
		finished := s.now()
		if !opt.Now.IsZero() {
			finished = now.Add(time.Second) // deterministic ordering in pinned tests
		}
		doc := FormatOutputDoc(claimed, res, started, finished)
		outPath, _ := s.WriteRunOutput(claimed.ID, doc, finished)
		fireID := fmt.Sprintf("%s-%d", claimed.ID, started.UnixNano())
		fire := FireRecord{
			FireID: fireID, JobID: claimed.ID, StartedAt: started, Finished: finished,
			Result: res, OutputPath: outPath, Owner: owner,
		}
		if opt.Delivery != nil {
			_ = opt.Delivery.Deliver(ctx, claimed, fire)
		}
		success := res.Error == "" && res.ExitCode == 0
		_, _ = s.MarkJobRun(claimed.ID, MarkOpts{
			Success: success, Error: res.Error, ExpectedFireOwner: owner,
			ExecutionID: fireID, Now: finished,
		})
		rep.Fired = append(rep.Fired, fire)
	}
	return rep, nil
}

func resolveMaxParallelWorkers(override int) int {
	if override != 0 {
		return override
	}
	if v := os.Getenv("HERMES_CRON_MAX_PARALLEL"); v != "" {
		n, err := strconv.Atoi(v)
		if err == nil {
			return n
		}
	}
	return 0 // unbounded (sequential in this port)
}
