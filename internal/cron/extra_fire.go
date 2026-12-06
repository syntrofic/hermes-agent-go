package cron

import "strings"

// ManualRunRestoreKey is official extra_fire.RESTORE_KEY.
const ManualRunRestoreKey = "manual_run_restore_at"

// ExtraFireQueued is official extra_fire.queued: a trigger_job run-now not yet
// claimed (next_run_at still holds the "now" stamp and the overwritten slot
// waits in manual_run_restore_at). advance_next_runs must leave these alone.
func ExtraFireQueued(j Job) bool {
	marker := asString(j.ManualRunAt)
	if marker == "" {
		return false
	}
	if marker != JobNextRun(j) {
		return false
	}
	return asString(j.ManualRunRestoreAt) != "" || j.ManualRunRestoreAt != nil
}

// ExtraFireIsExtra is official extra_fire.is_extra: fire_claim carries extra_slot.
func ExtraFireIsExtra(j Job) bool {
	m, ok := j.FireClaim.(map[string]any)
	if !ok || m == nil {
		return false
	}
	slot, _ := m["extra_slot"]
	return slot != nil && asString(slot) != ""
}

func asString(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

// IsRecurring is official constants.is_recurring.
func IsRecurring(j Job) bool {
	return j.Schedule.Kind == "cron" || j.Schedule.Kind == "interval"
}

// IsTerminalJob reports completed/cancelled/disabled terminal records.
func IsTerminalJob(j Job) bool {
	switch j.State {
	case "completed", "cancelled", "disabled":
		return true
	}
	return false
}
