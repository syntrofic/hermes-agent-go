package cron

import (
	"fmt"
	"strings"
	"time"
)

// TickReport is a due-scan of jobs.json at a controllable clock. P8a does not
// execute prompts, scripts, or delivery, and does not advance next_run_at, so
// official fire slots are not silently skipped.
type TickReport struct {
	Now     time.Time
	Due     []Job
	Skipped []Job // not runnable
}

func (s *Store) Tick(now time.Time) (TickReport, error) {
	if now.IsZero() {
		now = s.now()
	}
	f, err := s.Load()
	if err != nil {
		return TickReport{}, err
	}
	rep := TickReport{Now: now}
	for _, j := range f.Jobs {
		if !IsRunnable(j) {
			rep.Skipped = append(rep.Skipped, j)
			continue
		}
		if IsDue(j, now) {
			rep.Due = append(rep.Due, j)
		}
	}
	return rep, nil
}

func FormatTick(rep TickReport) string {
	var b strings.Builder
	if len(rep.Due) == 0 {
		b.WriteString("Cron tick: no jobs due.\n")
	} else {
		fmt.Fprintf(&b, "Cron tick: %d job(s) due; execution is not implemented yet in hermes-agent-go (jobs were not fired or advanced).\n", len(rep.Due))
		for _, j := range rep.Due {
			fmt.Fprintf(&b, "  %s  %s  next_run_at=%s\n", j.ID, j.Name, JobNextRun(j))
		}
	}
	return b.String()
}
