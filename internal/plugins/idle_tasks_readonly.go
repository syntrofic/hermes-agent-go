package plugins

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var idleTaskNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

const MinIdleIntervalHours = 1.0

// IdleTaskNameValid is official _NAME_RE gate.
func IdleTaskNameValid(name string) bool {
	return idleTaskNameRe.MatchString(name)
}

// IdleTaskNameError is official registration name ValueError typography.
func IdleTaskNameError(pluginID, name string) string {
	return fmt.Sprintf("Plugin '%s' idle task name %s must match %s",
		pluginID, pyQuote(name), idleTaskNameRe.String())
}

// IdleTaskFirstRunError is official first_run ValueError typography.
func IdleTaskFirstRunError(pluginID, name string) string {
	return fmt.Sprintf("Plugin '%s' idle task %s: first_run must be one of ('defer', 'immediate')",
		pluginID, pyQuote(name))
}

// IdleTaskNumbersError is official non-numeric interval typography.
func IdleTaskNumbersError(pluginID, name string) string {
	return fmt.Sprintf("Plugin '%s' idle task %s: interval_hours and min_idle_hours must be numbers",
		pluginID, pyQuote(name))
}

// IdleTaskFiniteError is official non-finite interval typography.
func IdleTaskFiniteError(pluginID, name string) string {
	return fmt.Sprintf("Plugin '%s' idle task %s: interval_hours and min_idle_hours must be finite",
		pluginID, pyQuote(name))
}

// NormalizeIdleInterval floors below MIN_INTERVAL_HOURS (returns floored value + whether floored).
func NormalizeIdleInterval(interval float64) (float64, bool) {
	if interval < MinIdleIntervalHours {
		return MinIdleIntervalHours, true
	}
	return interval, false
}

// BaseIdleState is official _base_state.
func BaseIdleState(pluginID, name string) map[string]any {
	return map[string]any{
		"plugin":                     pluginID,
		"task":                       name,
		"last_run_at":                nil,
		"run_count":                  0,
		"paused":                     false,
		"last_summary":               nil,
		"last_status":                nil,
		"last_error":                 nil,
		"last_run_duration_seconds":  nil,
		"interval_hours":             nil,
	}
}

// MergeIdleState overlays known keys from data onto _base_state (official load_state).
func MergeIdleState(pluginID, name string, data map[string]any) map[string]any {
	out := BaseIdleState(pluginID, name)
	if data == nil {
		return out
	}
	for k := range out {
		if v, ok := data[k]; ok {
			out[k] = v
		}
	}
	return out
}

// ParseIdleStateJSON parses fixture idle-task state JSON onto base (no write).
func ParseIdleStateJSON(text, pluginID, name string) map[string]any {
	baseName := name
	var data map[string]any
	if err := json.Unmarshal([]byte(text), &data); err != nil {
		return BaseIdleState(pluginID, baseName)
	}
	if baseName == "" {
		if t, ok := data["task"].(string); ok {
			baseName = t
		}
	}
	return MergeIdleState(pluginID, baseName, data)
}

// ParseISOTime approximates agent.idle_schedule.parse_iso.
func ParseISOTime(ts string) (time.Time, bool) {
	ts = strings.TrimSpace(ts)
	if ts == "" {
		return time.Time{}, false
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05.999999999",
		"2006-01-02T15:04:05",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, ts); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// FormatISOSeconds matches Python datetime.isoformat(timespec="seconds").
func FormatISOSeconds(t time.Time) string {
	if t.Location() == time.UTC || t.Location() == nil {
		// Python aware UTC uses +00:00; naive has no offset.
		if t.Location() == nil || (t.Location() == time.UTC && false) {
			return t.Format("2006-01-02T15:04:05")
		}
	}
	// Prefer fixed-zone formatting with seconds precision.
	t = t.Truncate(time.Second)
	if _, off := t.Zone(); off == 0 && t.Location() == time.UTC {
		return t.Format("2006-01-02T15:04:05+00:00")
	}
	s := t.Format("2006-01-02T15:04:05Z07:00")
	// Go uses Z for UTC; Python uses +00:00
	if strings.HasSuffix(s, "Z") {
		return strings.TrimSuffix(s, "Z") + "+00:00"
	}
	return s
}

// NextDueISO is official next_due: last_run_at + interval_hours, or "".
func NextDueISO(state map[string]any) string {
	if state == nil {
		return ""
	}
	lastRaw, _ := state["last_run_at"].(string)
	last, ok := ParseISOTime(lastRaw)
	if !ok {
		return ""
	}
	interval, ok := asFloat(state["interval_hours"])
	if !ok || math.IsInf(interval, 0) || math.IsNaN(interval) {
		return ""
	}
	due := last.Add(time.Duration(interval * float64(time.Hour)))
	// Preserve naive vs aware: if parse had no zone, Format without offset.
	if !strings.Contains(lastRaw, "+") && !strings.Contains(lastRaw, "Z") && !strings.Contains(lastRaw, "z") {
		return due.Format("2006-01-02T15:04:05")
	}
	return FormatISOSeconds(due.In(last.Location()))
}

func asFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil
	default:
		return 0, false
	}
}

// FormatIdleTaskListLine is official idle-tasks list row typography.
func FormatIdleTaskListLine(state map[string]any) string {
	plugin, _ := state["plugin"].(string)
	task, _ := state["task"].(string)
	paused, _ := state["paused"].(bool)
	status := "seeded"
	if paused {
		status = "paused"
	} else if s, ok := state["last_status"].(string); ok && s != "" {
		status = s
	}
	runCount := 0
	switch v := state["run_count"].(type) {
	case float64:
		runCount = int(v)
	case int:
		runCount = v
	}
	last := "-"
	if s, ok := state["last_run_at"].(string); ok && s != "" {
		last = s
	}
	next := NextDueISO(state)
	if next == "" {
		next = "-"
	}
	return fmt.Sprintf("%s:%s  %s  runs=%d  last=%s  next=%s", plugin, task, status, runCount, last, next)
}

// FormatIdleTaskDetailLine is the optional second list line (error preferred over summary).
func FormatIdleTaskDetailLine(state map[string]any) string {
	if state == nil {
		return ""
	}
	if e, ok := state["last_error"].(string); ok && e != "" {
		return "    " + e
	}
	if s, ok := state["last_summary"].(string); ok && s != "" {
		return "    " + s
	}
	return ""
}

// IdleTasksNoneSeeded is official empty list typography.
func IdleTasksNoneSeeded() string {
	return "No plugin idle tasks have been seeded in this profile."
}

// IdleTasksPauseNeedsPlugin is official pause/resume without plugin exit typography.
func IdleTasksPauseNeedsPlugin() string {
	return "hermes plugins idle-tasks: name the plugin to pause or resume a task"
}

// IdleTasksNotFound is official missing task SystemExit typography.
func IdleTasksNotFound(task, plugin string) string {
	return fmt.Sprintf("No idle task %s of plugin %s has run or been seeded in this profile",
		pyQuote(task), pyQuote(plugin))
}

// IdleTasksPausedResumed is official pause/resume confirmation.
func IdleTasksPausedResumed(plugin, task string, paused bool) string {
	word := "resumed"
	if paused {
		word = "paused"
	}
	return fmt.Sprintf("%s:%s %s", plugin, task, word)
}


// IdleDueResult is the read-only outcome of official _due / interval_due
// without persisting a seed.
type IdleDueResult struct {
	Due         bool
	WouldSeed   bool   // first observation would write last_run_at (defer path)
	SeedSummary string // official seed_summary when WouldSeed
}

const idleDeferSeedSummary = "deferred first run: runs after one interval"

// IdleMinIdleMet is the _run_one min_idle_hours gate (no execution).
func IdleMinIdleMet(idleForSeconds, minIdleHours float64) bool {
	if minIdleHours < 0 {
		minIdleHours = 0
	}
	return idleForSeconds >= minIdleHours*3600.0
}

// IntervalDueReadonly is official interval_due without save:
// missing/unparseable last_run_at → WouldSeed=true, Due=false (never writes).
func IntervalDueReadonly(lastRunAt any, intervalHours float64, now time.Time) IdleDueResult {
	last, ok := parseIdleLast(lastRunAt)
	if !ok {
		return IdleDueResult{Due: false, WouldSeed: true, SeedSummary: idleDeferSeedSummary}
	}
	// Official: naive last gets tzinfo=UTC before compare; then (now - last) >= interval.
	last = time.Date(last.Year(), last.Month(), last.Day(), last.Hour(), last.Minute(), last.Second(),
		last.Nanosecond(), time.UTC)
	now = now.UTC()
	due := !now.Before(last.Add(time.Duration(intervalHours * float64(time.Hour))))
	return IdleDueResult{Due: due}
}

func parseIdleLast(lastRunAt any) (time.Time, bool) {
	if lastRunAt == nil {
		return time.Time{}, false
	}
	s, ok := lastRunAt.(string)
	if !ok {
		return time.Time{}, false
	}
	return ParseISOTime(s)
}

// IdleDueReadonly is official _due without path/save:
// paused → not due; immediate + last_run_at is None → due; else IntervalDueReadonly.
func IdleDueReadonly(paused bool, lastRunAt any, firstRun string, intervalHours float64, now time.Time) IdleDueResult {
	if paused {
		return IdleDueResult{}
	}
	if lastRunAt == nil && firstRun == "immediate" {
		return IdleDueResult{Due: true}
	}
	return IntervalDueReadonly(lastRunAt, intervalHours, now)
}

// IdleRunGateReadonly combines min_idle + IdleDueReadonly (official _run_one
// pre-claim gates). Never claims, starts, or writes.
func IdleRunGateReadonly(idleForSeconds, minIdleHours float64, paused bool, lastRunAt any, firstRun string, intervalHours float64, now time.Time) IdleDueResult {
	if !IdleMinIdleMet(idleForSeconds, minIdleHours) {
		return IdleDueResult{}
	}
	return IdleDueReadonly(paused, lastRunAt, firstRun, intervalHours, now)
}
