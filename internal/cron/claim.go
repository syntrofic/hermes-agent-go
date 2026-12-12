package cron

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

// FireClaimTTL is official FIRE_CLAIM_TTL_SECONDS.
const FireClaimTTL = 300 * time.Second

// ClaimOpts configures ClaimJobForFire.
type ClaimOpts struct {
	TTL    time.Duration // 0 → FireClaimTTL
	Force  bool          // resume paused + claim (manual trigger-now)
	Manual bool          // off-tick run-now: do not stamp occurrence / do not skip next slot
	Now    time.Time
	due    *dispatch
}

// ClaimJobForFire is official claim_job_for_fire (subset): under WithJobsLock,
// refuse live claims / terminal / non-runnable jobs; stamp fire_claim; for
// recurring non-manual fires advance next_run_at again (composes with the
// pre-dispatch AdvanceNextRuns). Manual claims must not mark the next
// occurrence completed.
func (s *Store) ClaimJobForFire(jobID string, opt ClaimOpts) (Job, bool, error) {
	ttl := opt.TTL
	if ttl <= 0 {
		ttl = FireClaimTTL
	}
	now := opt.Now
	if now.IsZero() {
		now = s.now()
	}
	owner := machineID() + ":" + newJobID()
	var out Job
	var won bool
	err := s.WithJobsLock(func() error {
		f, err := s.Load()
		if err != nil {
			return err
		}
		idx := -1
		for i := range f.Jobs {
			if f.Jobs[i].ID == jobID {
				idx = i
				break
			}
		}
		if idx < 0 {
			return nil
		}
		j := &f.Jobs[idx]
		if opt.due != nil && !opt.due.matches(*j, now) {
			return nil
		}
		if IsTerminalJob(*j) {
			return nil
		}
		if !opt.Force && (!IsRunnable(*j) || asString(j.PausedAt) != "") {
			return nil
		}
		if claimIsLive(j.FireClaim, now, ttl) {
			return nil
		}
		if opt.Force {
			j.Enabled = true
			j.State = "scheduled"
			j.PausedAt = nil
			j.PausedReason = nil
		}
		claim := map[string]any{
			"by": owner,
			"at": formatISO(now.UTC()),
		}
		j.FireClaim = claim
		delete(j.Extra, "last_fire_error")

		if !opt.Manual && IsRecurring(*j) && !ExtraFireQueued(*j) {
			loc := jobLocation(*j, s.loc())
			next, _ := NextRun(j.Schedule, now, loc)
			if next != "" {
				j.NextRunAt = next
			}
		}
		// A manual fire leaves an unconsumed future slot and its repeat
		// budget intact. Once a slot is due, this run consumes it.
		if ExtraFireQueued(*j) || opt.Manual {
			slot := JobNextRun(*j)
			if ExtraFireQueued(*j) {
				slot = asString(j.ManualRunRestoreAt)
			}
			if instant, err := parseISO(slot, s.loc()); err == nil && instant.After(now) {
				claim["extra_slot"] = slot
				j.NextRunAt = slot
				j.ManualRunRestoreAt = nil
			}
		}

		if err := s.Save(f); err != nil {
			return err
		}
		out = f.Jobs[idx]
		won = true
		return nil
	})
	return out, won, err
}

func claimIsLive(claim any, now time.Time, ttl time.Duration) bool {
	m, ok := claim.(map[string]any)
	if !ok || m == nil {
		return false
	}
	at := asString(m["at"])
	if at == "" {
		return false
	}
	t, err := parseISO(at, time.UTC)
	if err != nil {
		return false
	}
	if age := now.Sub(t); age < 0 || age >= ttl {
		return false
	}
	// A worker that adopts a claim outlives its dispatching gateway. Only
	// release a same-host claim when the recorded owner is provably dead.
	owner := asString(m["adopted_by"])
	if owner == "" {
		owner = asString(m["by"])
	}
	host, pidToken, ok := strings.Cut(owner, ":")
	if local, err := os.Hostname(); ok && err == nil && local == host {
		pidText, _, _ := strings.Cut(pidToken, ":")
		if pid, err := strconv.ParseInt(pidText, 10, 32); err == nil && pid > 0 {
			return proc.PidExists(int(pid)) && !proc.IsZombie(int(pid))
		}
	}
	return true
}

func machineID() string {
	if v := os.Getenv("HERMES_MACHINE_ID"); v != "" {
		return v
	}
	host, _ := os.Hostname()
	if host == "" {
		host = "unknown"
	}
	return fmt.Sprintf("%s:%d", host, os.Getpid())
}

func fireClaimOwner(claim any) string {
	m, ok := claim.(map[string]any)
	if !ok {
		return ""
	}
	return asString(m["by"])
}
