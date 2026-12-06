package plugins

import (
	"fmt"
	"math"
	"path"
	"strings"
)

// IdleTaskRun is official IdleTaskRun (plain data; no execution).
type IdleTaskRun struct {
	Name           string
	IdleForSeconds float64
	LastRunAt      string // empty → None on immediate first run
	RunCount       int
}

// IdleTaskSpecData is official IdleTaskSpec without ctx/fn (fixture registration shape).
type IdleTaskSpecData struct {
	PluginID      string
	Name          string
	IntervalHours float64
	MinIdleHours  float64
	FirstRun      string
}

// IdleTaskRegistryKey is official "<plugin id>:<name>".
func IdleTaskRegistryKey(pluginID, name string) string {
	return pluginID + ":" + name
}

// IdleTaskStateRelPath is official state_path relative to plugin data dir
// (idle-tasks/<name>.json). No mkdir / no absolute home.
func IdleTaskStateRelPath(taskName string) string {
	return path.Join("idle-tasks", taskName+".json")
}

// IdleTaskLockRelPath is the claim lock beside the state file.
func IdleTaskLockRelPath(taskName string) string {
	return path.Join("idle-tasks", "."+taskName+".lock")
}

// BuildIdleTaskSpec is official build_idle_task_spec validation (no register/exec).
// Returns floored interval when below MinIdleIntervalHours.
func BuildIdleTaskSpec(pluginID, name string, intervalHours, minIdleHours any, firstRun string) (IdleTaskSpecData, error) {
	if !IdleTaskNameValid(name) {
		return IdleTaskSpecData{}, fmt.Errorf("%s", IdleTaskNameError(pluginID, name))
	}
	if firstRun != "defer" && firstRun != "immediate" {
		return IdleTaskSpecData{}, fmt.Errorf("%s", IdleTaskFirstRunError(pluginID, name))
	}
	interval, okI := asFloat(intervalHours)
	idle, okIdle := asFloat(minIdleHours)
	if !okI || !okIdle {
		return IdleTaskSpecData{}, fmt.Errorf("%s", IdleTaskNumbersError(pluginID, name))
	}
	if math.IsInf(interval, 0) || math.IsNaN(interval) || math.IsInf(idle, 0) || math.IsNaN(idle) {
		return IdleTaskSpecData{}, fmt.Errorf("%s", IdleTaskFiniteError(pluginID, name))
	}
	if idle < 0 {
		idle = 0
	}
	interval, _ = NormalizeIdleInterval(interval)
	return IdleTaskSpecData{
		PluginID:      pluginID,
		Name:          name,
		IntervalHours: interval,
		MinIdleHours:  idle,
		FirstRun:      firstRun,
	}, nil
}

// NewIdleTaskRun builds the payload a task fn would receive (no call).
func NewIdleTaskRun(name string, idleForSeconds float64, lastRunAt string, runCount int) IdleTaskRun {
	return IdleTaskRun{
		Name:           name,
		IdleForSeconds: idleForSeconds,
		LastRunAt:      lastRunAt,
		RunCount:       runCount,
	}
}

// TruncateIdleSummary is official summary trim to _SUMMARY_MAX_CHARS.
func TruncateIdleSummary(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	const max = 2000
	if len(s) <= max {
		return s
	}
	return s[:max]
}

// FormatIdleTaskErrorBoundary is official execute exception status/error trim.
func FormatIdleTaskErrorBoundary(excType, msg string) (status, errText string) {
	status = "error"
	errText = excType + ": " + msg
	if len(errText) > 500 {
		errText = errText[:500]
	}
	return status, errText
}
