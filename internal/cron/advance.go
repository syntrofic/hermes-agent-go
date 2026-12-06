package cron

import "time"

// AdvanceNextRuns is official advance_next_runs: under WithJobsLock, bump
// next_run_at for recurring due ids. One-shots and ExtraFireQueued jobs are
// skipped (the claim restores their slot). Returns how many were advanced.
//
// Call this BEFORE any execution (at-most-once). If the save fails, the caller
// must drop recurring jobs from the due set rather than fire them.
func (s *Store) AdvanceNextRuns(jobIDs []string, now time.Time) (int, error) {
	if len(jobIDs) == 0 {
		return 0, nil
	}
	if now.IsZero() {
		now = s.now()
	}
	want := map[string]struct{}{}
	for _, id := range jobIDs {
		want[id] = struct{}{}
	}
	var advanced int
	err := s.WithJobsLock(func() error {
		f, err := s.Load()
		if err != nil {
			return err
		}
		changed := false
		for i := range f.Jobs {
			j := &f.Jobs[i]
			if _, ok := want[j.ID]; !ok {
				continue
			}
			if IsTerminalJob(*j) {
				continue
			}
			if !IsRecurring(*j) {
				continue
			}
			if ExtraFireQueued(*j) {
				continue
			}
			loc := jobLocation(*j, s.loc())
			next, _ := NextRun(j.Schedule, now, loc)
			if next == "" || next == JobNextRun(*j) {
				continue
			}
			j.NextRunAt = next
			advanced++
			changed = true
		}
		if changed {
			return s.Save(f)
		}
		return nil
	})
	return advanced, err
}
