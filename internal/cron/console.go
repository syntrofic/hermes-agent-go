package cron

import (
	"errors"
	"fmt"
)

// ConsoleChange atomically updates the schedule without starting a model turn
// from the console. A trigger is a single extra occurrence on the next tick.
func (s *Store) ConsoleChange(action, ref, at string, runNow bool) (Job, error) {
	var out Job
	err := s.WithJobsLock(func() error {
		current, err := s.Resolve(ref)
		if err != nil {
			return err
		}
		if action == "resume" {
			if runNow && at != "" {
				return errors.New("Use exactly one of --at or --run-now.")
			}
			if runNow || at != "" {
				j, err := s.RearmOneshot(current.ID, at)
				if err != nil {
					return err
				}
				if j == nil {
					return JobNotFoundError(ref)
				}
				out = *j
				return nil
			}
			out, err = s.Resume(current.ID)
			return err
		}
		out, err = s.update(current.ID, func(j *Job) error {
			switch action {
			case "pause":
				j.Enabled = false
				j.State = "paused"
				j.PausedAt = formatISO(s.now().UTC())
				j.PausedReason = "paused from hermes console"
			case "run":
				if IsTerminalJob(*j) {
					return fmt.Errorf("Cannot run: job '%s' is %s (terminal). Create a new occurrence with 'hermes cron resume %s --run-now' or '--at <ISO-8601>'.", j.Name, j.State, j.Name)
				}
				if !IsRunnable(*j) || asString(j.PausedAt) != "" {
					return errors.New(NotRunnableError)
				}
				if !ExtraFireQueued(*j) {
					j.ManualRunRestoreAt = j.NextRunAt
				}
				j.Enabled = true
				j.State = "scheduled"
				j.PausedAt = nil
				j.PausedReason = nil
				j.ManualRunAt = formatISO(s.now())
				j.NextRunAt = j.ManualRunAt
				j.ManualRunPrompt = nil
			default:
				return errors.New("unknown console action")
			}
			return nil
		})
		return err
	})
	return out, err
}
