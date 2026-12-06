package cron

import (
	"time"
)

// MarkOpts configures MarkJobRun.
type MarkOpts struct {
	Success           bool
	Error             string
	DeliveryError     string
	Status            string // explicit override
	ExpectedFireOwner string // empty → skip owner check
	ExecutionID       string
	Now               time.Time
}

// MarkJobRun is official mark_job_run (happy-path subset): update last_run_*,
// clear fire_claim, recompute next_run_at for scheduled fires, leave oneshots
// as state=completed (retained; sweep by retention later). Extra fires do not
// bump repeat.completed or consume the pending occurrence.
func (s *Store) MarkJobRun(jobID string, opt MarkOpts) (bool, error) {
	now := opt.Now
	if now.IsZero() {
		now = s.now()
	}
	nowISO := formatISO(now.UTC())
	var ok bool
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
		if opt.ExpectedFireOwner != "" && fireClaimOwner(j.FireClaim) != opt.ExpectedFireOwner {
			return nil
		}
		extra := ExtraFireIsExtra(*j)

		j.LastRunAt = nowISO
		status := opt.Status
		if status == "" {
			switch {
			case opt.DeliveryError != "" && opt.Success:
				status = "delivery_failed"
			case opt.Success:
				status = "ok"
			default:
				status = "error"
			}
		}
		j.LastStatus = status
		if opt.Error != "" {
			j.LastError = opt.Error
		} else if opt.Success {
			j.LastError = nil
		}

		if extra {
			// Settle extra fire: clear claim + manual markers; keep next_run_at / repeat.
			j.FireClaim = nil
			j.ManualRunAt = nil
			j.ManualRunPrompt = nil
			// next_run_at already restored to pending slot at claim time
		} else if j.Schedule.Kind == "once" {
			j.FireClaim = nil
			j.RunClaim = nil
			j.State = "completed"
			j.Enabled = false
			j.NextRunAt = nil
			j.Repeat.Completed++
		} else if IsRecurring(*j) {
			j.FireClaim = nil
			if opt.Success || status == "ok" || status == "error" || status == "delivery_failed" {
				if j.Repeat.Times != nil {
					j.Repeat.Completed++
					if j.Repeat.Completed >= *j.Repeat.Times {
						j.State = "completed"
						j.Enabled = false
						j.NextRunAt = nil
					} else {
						loc := jobLocation(*j, s.loc())
						next, _ := NextRun(j.Schedule, now, loc)
						if next != "" {
							j.NextRunAt = next
						}
					}
				} else {
					loc := jobLocation(*j, s.loc())
					next, _ := NextRun(j.Schedule, now, loc)
					if next != "" {
						j.NextRunAt = next
					}
				}
			}
		} else {
			j.FireClaim = nil
		}

		if err := s.Save(f); err != nil {
			return err
		}
		ok = true
		return nil
	})
	return ok, err
}
