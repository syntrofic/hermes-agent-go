package cron

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// ActiveRecords reads raw records because doctor needs to report even malformed
// fields (a bad grace override or a missing next_run_at, for example).
func (s *Store) ActiveRecords() ([]map[string]any, error) {
	jobs, err := s.LoadJobsRaw()
	if err != nil {
		return nil, err
	}
	active := jobs[:0]
	for _, j := range jobs {
		if v, exists := j["enabled"]; exists && !recordTruthy(v) {
			continue
		}
		j["name"] = displayName(j)
		if asString(j["id"]) == "" {
			j["id"] = "unknown"
		}
		active = append(active, j)
	}
	return active, nil
}

func recordTruthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case float64:
		return t != 0
	case string:
		return t != ""
	case []any:
		return len(t) > 0
	case map[string]any:
		return len(t) > 0
	}
	return true
}

func shortReason(text string) string {
	first, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	parts := []rune(strings.Join(strings.Fields(first), " "))
	if len(parts) > 120 {
		return string(parts[:119]) + "…"
	}
	if len(parts) == 0 {
		return "no details"
	}
	return string(parts)
}

func dispatchLabel(d map[string]any) string {
	switch d["kind"] {
	case "late":
		return "late"
	case "catch_up":
		return "catch-up after missed fire"
	}
	return ""
}

func lateBy(d map[string]any) string {
	v, ok := d["lateness_seconds"]
	if !ok {
		return "0s"
	}
	n, err := strconv.ParseFloat(fmt.Sprint(v), 64)
	if err != nil {
		return "?"
	}
	return formatLateness(n)
}

func fieldOr(j map[string]any, k, def string) string {
	if v, ok := j[k]; ok {
		return pyval.Str(v)
	}
	return def
}

func normalizeGrace(v any) (any, error) {
	if v == nil {
		return nil, nil
	}
	if _, ok := v.(bool); ok {
		return nil, fmt.Errorf("grace_minutes must be a whole number of minutes (0 = never catch up), not a boolean.")
	}
	text := strings.TrimSpace(fmt.Sprint(v))
	if text == "" {
		return nil, nil
	}
	n, err := strconv.Atoi(text)
	if err != nil {
		return nil, fmt.Errorf("grace_minutes must be a whole number of minutes, not %s.", pyval.Repr(v))
	}
	if n < 0 || n > 1440 {
		return nil, fmt.Errorf("grace_minutes must be between 0 and 1440 (0 = never catch up), got %d.", n)
	}
	return n, nil
}

// resolveExistingPrefix follows existing symlinks even when the leaf is
// missing, as Path.resolve(strict=False) does for diagnostic paths.
func resolveExistingPrefix(path string) string {
	path = filepath.Clean(path)
	var tail []string
	for {
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			path = resolved
			break
		}
		if parent := filepath.Dir(path); parent == path {
			break
		}
		tail = append(tail, filepath.Base(path))
		path = filepath.Dir(path)
	}
	for i := len(tail) - 1; i >= 0; i-- {
		path = filepath.Join(path, tail[i])
	}
	return path
}

func (s *Store) scriptIssue(script string) string {
	root := resolveExistingPrefix(filepath.Join(s.Home, "scripts"))
	path := expandUser(script)
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	path = resolveExistingPrefix(path)
	if rel, err := filepath.Rel(root, path); err != nil || !filepath.IsLocal(rel) {
		return fmt.Sprintf("script resolves outside %s: %s", root, pyval.Repr(script))
	}
	if st, err := os.Stat(path); err != nil {
		return "script not found: " + path
	} else if !st.Mode().IsRegular() {
		return "script path is not a file: " + path
	}
	return ""
}

// DoctorIssues is hermes_cli.cron._cron_doctor_issues_for_job, in report order.
func (s *Store) DoctorIssues(j map[string]any) []string {
	var issues []string
	add := func(v string, args ...any) { issues = append(issues, fmt.Sprintf(v, args...)) }
	id := fieldOr(j, "id", "<id>")
	switch strings.ToLower(asString(j["last_status"])) {
	case "", "ok", "delivery_failed", "delivery_queued":
	default:
		reason := asString(j["last_error"])
		if reason == "" {
			reason = "unknown error"
		}
		add("last run failed: %s", reason)
	}
	if msg := asString(j["last_delivery_error"]); msg != "" {
		add("last run finished but the result was not delivered (%s). Check the target with `hermes cron status` or change it with `hermes cron edit %s --deliver <target>`.", shortReason(msg), id)
	}
	if v := j["last_delivery_unverified"]; recordTruthy(v) {
		targets := pyval.Str(v)
		if list, ok := v.([]any); ok {
			var ss []string
			for _, x := range list {
				ss = append(ss, pyval.Str(x))
			}
			targets = strings.Join(ss, ", ")
		}
		add("last delivery unverified (adapter acked without evidence): %s", targets)
	}
	if d, ok := j["last_dispatch"].(map[string]any); ok && dispatchLabel(d) != "" {
		add("last fire was %s (scheduled %s, %s late). This warning clears at the next on-time fire.", dispatchLabel(d), fieldOr(d, "scheduled_at", "?"), lateBy(d))
	}
	if d, ok := j["last_fire_error"].(map[string]any); ok && asString(d["detail"]) != "" {
		add("missed scheduled fire at %s: %s. The messaging gateway was unreachable. Run `hermes gateway restart`, then `hermes cron run %s` to run it now.", fieldOr(d, "at", "?"), shortReason(asString(d["detail"])), id)
	}
	if j["state"] != "completed" {
		next := asString(j["next_run_at"])
		if next == "" {
			add("active job has no next_run_at")
		} else if dt, err := parseISO(next, time.Local); err != nil {
			add("next_run_at is not a valid timestamp: %s", pyval.Repr(next))
		} else if age := s.now().Sub(dt); age > overdueGraceSeconds*time.Second {
			amount := fmt.Sprintf("%.0fm", age.Minutes())
			if age >= time.Hour {
				amount = fmt.Sprintf("%.1fh", age.Hours())
			}
			add("next_run_at is %s overdue — job is not firing (is the scheduler running?)", amount)
		}
	}
	script := asString(j["script"])
	if script == "" && j["no_agent"] == true {
		add("no-agent job has no script")
	}
	if script != "" {
		if issue := s.scriptIssue(script); issue != "" {
			issues = append(issues, issue)
		}
	}
	if wd := asString(j["workdir"]); wd != "" {
		if _, err := os.Stat(expandUser(wd)); err != nil {
			add("workdir not found: %s", wd)
		}
	}
	if tz := asString(j["timezone"]); tz != "" {
		if _, err := time.LoadLocation(tz); err != nil || tz == "Local" {
			add("timezone %s is not a valid IANA zone; the job falls back to the profile timezone", pyval.Repr(j["timezone"]))
		}
	}
	if v := j["grace_minutes"]; v != nil {
		sched, _ := j["schedule"].(map[string]any)
		if _, err := normalizeGrace(v); err != nil {
			add("grace_minutes is unusable (%v)", err)
		} else if sched["kind"] != "cron" {
			add("grace_minutes has no effect on a non-cron schedule")
		}
	}
	return issues
}

type TickerHealth struct {
	Heartbeat, Success float64 // seconds, -1 for a missing/unreadable marker
	Writer             int
	Error              string
}

func (s *Store) TickerHealth() TickerHealth {
	read := func(name string) string {
		data, _ := os.ReadFile(filepath.Join(s.Dir(), name))
		return strings.TrimPrefix(string(data), "\ufeff")
	}
	now := float64(s.now().UnixMicro()) / 1e6
	age := func(fields []string) float64 {
		if len(fields) > 0 {
			if epoch, err := strconv.ParseFloat(fields[0], 64); err == nil && !math.IsNaN(epoch) && !math.IsInf(epoch, 0) {
				return max(0, now-epoch)
			}
		}
		return -1
	}
	hb := strings.Fields(read(heartbeatName))
	h := TickerHealth{Heartbeat: age(hb), Success: age(strings.Fields(read(lastSuccessName)))}
	if len(hb) > 1 {
		h.Writer, _ = strconv.Atoi(hb[1])
	}
	_, message, _ := strings.Cut(read("ticker_last_error"), "\n")
	h.Error = strings.TrimSpace(message)
	return h
}

func FormatLateness(seconds float64) string { return formatLateness(seconds) }

// ActiveSummary compares instants, preserving the stored offset of the earliest run.
func (s *Store) ActiveSummary(jobs []map[string]any) string {
	if len(jobs) == 0 {
		return "  No active jobs\n"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "  %d active job(s)\n", len(jobs))
	var earliest time.Time
	var stamp string
	var late []string
	for _, j := range jobs {
		raw := asString(j["next_run_at"])
		if t, err := parseISO(raw, time.Local); err == nil && (earliest.IsZero() || t.Before(earliest)) {
			earliest, stamp = t, raw
		}
		if d, ok := j["last_dispatch"].(map[string]any); ok && dispatchLabel(d) != "" {
			late = append(late, fmt.Sprintf("    %s  %s: %s, scheduled %s, ran %s (%s late)\n", j["id"], j["name"], dispatchLabel(d), fieldOr(d, "scheduled_at", "?"), fieldOr(d, "dispatched_at", "?"), lateBy(d)))
		}
	}
	if stamp != "" {
		if age := s.now().Sub(earliest).Seconds(); age > overdueGraceSeconds {
			fmt.Fprintf(&b, "  ⚠ Next run %s is OVERDUE — passed %s ago but the job has not fired (is the scheduler running?)\n", stamp, formatLateness(age))
		} else {
			fmt.Fprintf(&b, "  Next run: %s\n", stamp)
		}
	}
	if len(late) > 0 {
		fmt.Fprintf(&b, "\n  ⚠ %d job(s) last fired late:\n", len(late))
		b.WriteString(strings.Join(late, ""))
	}
	return b.String()
}
