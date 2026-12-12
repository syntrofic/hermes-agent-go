package cron

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"time"
)

var errRearmRecurring = errors.New("Cannot re-arm recurring jobs: re-arm is one-shot-only; use plain resume or cron run.")

// rawJobIndex resolves an exact ID first, then a unique case-insensitive name.
// The caller keeps the jobs lock through validation and the eventual save.
func rawJobIndex(jobs []map[string]any, ref string) (int, error) {
	if ref == "" {
		return -1, nil
	}
	idx := -1
	var ids []string
	for i, j := range jobs {
		id, _ := j["id"].(string)
		if id == ref {
			return i, nil
		}
		if name, _ := j["name"].(string); strings.EqualFold(name, ref) {
			idx = i
			ids = append(ids, id)
		}
	}
	if len(ids) > 1 {
		return -1, AmbiguousJobError(ref, ids)
	}
	return idx, nil
}

// displayName mirrors _normalize_job_record without adding defaults to the store.
func displayName(j map[string]any) string {
	if name := asString(j["name"]); name != "" {
		return name
	}
	skill := asString(j["skill"])
	if skills, ok := j["skills"].([]any); ok && len(skills) > 0 {
		skill = asString(skills[0])
	}
	for _, v := range []any{j["prompt"], skill, j["script"], j["id"]} {
		if text := asString(v); text != "" {
			r := []rune(text)
			return strings.TrimSpace(string(r[:min(50, len(r))]))
		}
	}
	return "unknown"
}

func runClaimTTL() time.Duration {
	timeout, _ := strconv.ParseFloat(strings.TrimSpace(os.Getenv("HERMES_CRON_TIMEOUT")), 64)
	if timeout > 600 {
		return time.Duration(3 * timeout * float64(time.Second))
	}
	return 30 * time.Minute
}

// RearmOneshot creates a new occurrence without discarding the last run's
// history, repeat limit, or any fields added by other Hermes versions.
// An empty at means --run-now. A nil result indicates a missing job.
func (s *Store) RearmOneshot(ref, at string) (*Job, error) {
	var out *Job
	err := s.WithJobsLock(func() error {
		doc, err := s.loadRawDocUnlocked()
		if err != nil {
			return err
		}
		jobs, err := jobsFromDoc(doc)
		if err != nil {
			return err
		}
		i, err := rawJobIndex(jobs, ref)
		if err != nil || i < 0 {
			return err
		}
		j := jobs[i]
		now := s.now().Truncate(time.Microsecond)
		if at == "" {
			at = formatPreciseISO(now)
		}
		sched, err := ParseSchedule(at, now, s.loc())
		if err != nil {
			return err
		}
		if sched.Kind != "once" {
			return errRearmRecurring
		}
		if _, past := NextRun(sched, now, s.loc()); past {
			return OneshotPastGraceError(sched.RunAt)
		}
		if claimIsLive(j["run_claim"], now, runClaimTTL()) {
			return errors.New("Cannot re-arm one-shot over a live run claim.")
		}
		if claimIsLive(j["fire_claim"], now, FireClaimTTL) {
			return errors.New("Cannot re-arm one-shot over a live fire claim.")
		}
		old, _ := j["schedule"].(map[string]any)
		if old["kind"] != "once" {
			return errRearmRecurring
		}
		repeat, _ := j["repeat"].(map[string]any)
		if repeat == nil {
			repeat = map[string]any{}
		}
		repeat["completed"] = 0
		j["schedule"], j["schedule_display"], j["repeat"] = sched, sched.Display, repeat
		j["run_claim"], j["fire_claim"] = nil, nil
		j["enabled"], j["state"], j["paused_at"], j["paused_reason"] = true, "scheduled", nil, nil
		j["next_run_at"] = sched.RunAt
		if err := s.saveJobsRawUnlocked(jobs, doc); err != nil {
			return err
		}
		out = &Job{ID: asString(j["id"]), Name: displayName(j), Schedule: sched, NextRunAt: sched.RunAt, State: "scheduled", Enabled: true}
		return nil
	})
	return out, err
}
