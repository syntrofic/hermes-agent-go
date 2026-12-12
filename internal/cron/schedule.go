package cron

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	robfig "github.com/robfig/cron/v3"
)

const OneshotGraceSeconds = 120

var durationRE = regexp.MustCompile(`^(\d*)\s*(m|min|mins|minute|minutes|h|hr|hrs|hour|hours|d|day|days)$`)

var durationMult = map[byte]int{'m': 1, 'h': 60, 'd': 1440}

var weekdayToCronDOW = map[string]string{
	"sunday": "0", "sun": "0",
	"monday": "1", "mon": "1",
	"tuesday": "2", "tue": "2", "tues": "2",
	"wednesday": "3", "wed": "3", "weds": "3",
	"thursday": "4", "thu": "4", "thur": "4", "thurs": "4",
	"friday": "5", "fri": "5",
	"saturday": "6", "sat": "6",
}

var dayspecToCronDOW = map[string]string{
	"day": "*", "daily": "*", "everyday": "*",
	"weekday": "1-5", "weekdays": "1-5",
	"weekend": "0,6", "weekends": "0,6",
}

var clockRE = regexp.MustCompile(`^(\d{1,2})(?::(\d{2}))?(am|pm)?$`)
var isoDateRE = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}`)
var cronFieldRE = regexp.MustCompile(`^[A-Za-z\d*\-,/]+$`)

// Schedule is official parse_schedule output (kind once|interval|cron).
type Schedule struct {
	Kind    string `json:"kind"`
	Minutes int    `json:"minutes,omitempty"`
	Expr    string `json:"expr,omitempty"`
	RunAt   string `json:"run_at,omitempty"`
	Display string `json:"display"`
}

func InvalidDurationError(s string) error {
	return fmt.Errorf("Invalid duration: '%s'. Use format like '30m', '2h', '1d', or a bare unit like 'hour' (defaults to 1).", s)
}

func InvalidScheduleError(original string) error {
	return fmt.Errorf("Invalid schedule '%s'. Use:\n"+
		"  - Interval: '30m', 'every 30m', 'every 2h' (recurring)\n"+
		"  - One-shot delay: 'in 30m', 'in 2h' (fires once)\n"+
		"  - Weekly/daily: 'every monday 9am', 'weekdays at 9am' (recurring)\n"+
		"  - Cron: '0 9 * * *' (cron expression)\n"+
		"  - Timestamp: '2026-02-03T14:00:00' (one-shot at time)", original)
}

// ParseDuration is official parse_duration (result in minutes).
func ParseDuration(s string) (int, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	m := durationRE.FindStringSubmatch(s)
	if m == nil {
		return 0, InvalidDurationError(s)
	}
	value := 1
	if m[1] != "" {
		n, err := strconv.Atoi(m[1])
		if err != nil {
			return 0, InvalidDurationError(s)
		}
		value = n
	}
	return value * durationMult[m[2][0]], nil
}

func parseClockTime(text string) (hour, minute int, ok bool) {
	t := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(text), " ", ""))
	if t == "" {
		return 0, 0, false
	}
	if t == "noon" || t == "midday" {
		return 12, 0, true
	}
	if t == "midnight" {
		return 0, 0, true
	}
	m := clockRE.FindStringSubmatch(t)
	if m == nil {
		return 0, 0, false
	}
	hour, _ = strconv.Atoi(m[1])
	if m[2] != "" {
		minute, _ = strconv.Atoi(m[2])
	}
	meridiem := m[3]
	if meridiem != "" {
		if hour < 1 || hour > 12 {
			return 0, 0, false
		}
		hour = hour % 12
		if meridiem == "pm" {
			hour += 12
		}
	}
	if hour > 23 || minute > 59 {
		return 0, 0, false
	}
	return hour, minute, true
}

func naturalEveryToCron(rest string) string {
	tokens := strings.Fields(strings.ReplaceAll(strings.ToLower(rest), ",", " "))
	if len(tokens) == 0 {
		return ""
	}
	dow, ok := dayspecToCronDOW[tokens[0]]
	idx := 1
	if !ok {
		var days []string
		idx = len(tokens)
		for i, tok := range tokens {
			if tok == "and" {
				continue
			}
			mapped, found := weekdayToCronDOW[tok]
			if !found {
				idx = i
				break
			}
			dup := false
			for _, d := range days {
				if d == mapped {
					dup = true
					break
				}
			}
			if !dup {
				days = append(days, mapped)
			}
		}
		if len(days) == 0 {
			return ""
		}
		dow = strings.Join(days, ",")
	}
	timeTokens := tokens[idx:]
	if len(timeTokens) > 0 && timeTokens[0] == "at" {
		timeTokens = timeTokens[1:]
	}
	if len(timeTokens) == 0 {
		return ""
	}
	hour, minute, ok := parseClockTime(strings.Join(timeTokens, " "))
	if !ok {
		return ""
	}
	return fmt.Sprintf("%d %d * * %s", minute, hour, dow)
}

func validateCronExpr(expr, display, missing, invalidLabel string) (Schedule, error) {
	if _, err := parseCron(expr); err != nil {
		if strings.Contains(err.Error(), "missing croniter") {
			return Schedule{}, fmt.Errorf("%s Install with: pip install croniter", missing)
		}
		return Schedule{}, fmt.Errorf("Invalid %s '%s': %v", invalidLabel, display, err)
	}
	return Schedule{Kind: "cron", Expr: expr, Display: display}, nil
}

func parseCron(expr string) (robfig.Schedule, error) {
	fields := strings.Fields(expr)
	var parser robfig.Parser
	switch {
	case len(fields) == 5:
		parser = robfig.NewParser(robfig.Minute | robfig.Hour | robfig.Dom | robfig.Month | robfig.Dow)
	case len(fields) == 6:
		parser = robfig.NewParser(robfig.Second | robfig.Minute | robfig.Hour | robfig.Dom | robfig.Month | robfig.Dow)
	default:
		return nil, fmt.Errorf("expected 5 or 6 cron fields")
	}
	return parser.Parse(expr)
}

// ParseSchedule is official parse_schedule. now/loc pin oneshot "in 30m" and naive timestamps.
func ParseSchedule(schedule string, now time.Time, loc *time.Location) (Schedule, error) {
	schedule = strings.TrimSpace(schedule)
	original := schedule
	lower := strings.ToLower(schedule)
	isEvery := strings.HasPrefix(lower, "every ")
	rest := lower
	if isEvery {
		rest = strings.TrimSpace(schedule[6:])
	}
	if expr := naturalEveryToCron(rest); expr != "" {
		example := "weekdays at 9am"
		if isEvery {
			example = "every monday 9am"
		}
		return validateCronExpr(expr, original,
			fmt.Sprintf("Weekday/time schedules like '%s' require the 'croniter' package.", example),
			"schedule")
	}
	if isEvery {
		mins, err := ParseDuration(rest)
		if err != nil {
			return Schedule{}, err
		}
		return intervalSchedule(mins), nil
	}
	parts := strings.Fields(schedule)
	if len(parts) >= 5 {
		ok := true
		for _, p := range parts[:5] {
			if !cronFieldRE.MatchString(p) {
				ok = false
				break
			}
		}
		if ok {
			return validateCronExpr(schedule, schedule, "Cron expressions require 'croniter' package.", "cron expression")
		}
	}
	if strings.Contains(schedule, "T") || isoDateRE.MatchString(schedule) {
		dt, err := parseISO(schedule, loc)
		if err != nil {
			return Schedule{}, fmt.Errorf("Invalid timestamp '%s': %v", schedule, err)
		}
		return Schedule{
			Kind:    "once",
			RunAt:   formatPreciseISO(dt),
			Display: "once at " + dt.Format("2006-01-02 15:04"),
		}, nil
	}
	if strings.HasPrefix(lower, "in ") {
		durationStr := strings.TrimSpace(schedule[3:])
		mins, err := ParseDuration(durationStr)
		if err != nil {
			return Schedule{}, fmt.Errorf("Invalid duration '%s' after 'in '. Use e.g. 'in 30m', 'in 2h'.", durationStr)
		}
		if loc == nil {
			loc = now.Location()
		}
		runAt := now.UTC().Add(time.Duration(mins) * time.Minute).In(loc)
		return Schedule{Kind: "once", RunAt: formatPreciseISO(runAt), Display: "once in " + durationStr}, nil
	}
	if mins, err := ParseDuration(schedule); err == nil {
		return intervalSchedule(mins), nil
	}
	return Schedule{}, InvalidScheduleError(original)
}

func intervalSchedule(minutes int) Schedule {
	return Schedule{Kind: "interval", Minutes: minutes, Display: fmt.Sprintf("every %dm", minutes)}
}

func parseISO(s string, loc *time.Location) (time.Time, error) {
	if loc == nil {
		loc = time.UTC
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	if len(s) > 10 && s[10] == ' ' {
		s = s[:10] + "T" + s[11:]
	}
	layouts := []string{
		"2006-01-02T15:04:05Z07:00", "2006-01-02T15:04Z07:00",
		"2006-01-02T15:04:05Z0700", "2006-01-02T15:04Z0700",
		"2006-01-02T15:04:05.999999999",
		"2006-01-02T15:04:05",
		"2006-01-02T15:04",
		"2006-01-02 15:04:05",
		"2006-01-02 15:04",
		"2006-01-02",
	}
	for _, l := range layouts {
		if t, err := time.ParseInLocation(l, s, loc); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognized timestamp")
}

func formatISO(t time.Time) string {
	// Python datetime.isoformat() uses +00:00 rather than Z.
	return t.Format("2006-01-02T15:04:05-07:00")
}

// NextRun is official compute_next_run. A one-shot more than OneshotGraceSeconds in the
// past returns ("", true) so callers can raise the official grace typography.
func NextRun(sched Schedule, now time.Time, loc *time.Location) (iso string, pastGrace bool) {
	if loc == nil {
		loc = now.Location()
		if loc == nil {
			loc = time.UTC
		}
	}
	switch sched.Kind {
	case "once":
		dt, err := parseISO(sched.RunAt, loc)
		if err != nil {
			return "", false
		}
		if dt.After(now) || now.Sub(dt) <= OneshotGraceSeconds*time.Second {
			return sched.RunAt, false
		}
		return "", true
	case "interval":
		if sched.Minutes == 0 && sched.Display == "every 0m" {
			// 0 is a valid parsed duration? "0m" matches and returns 0; next is now.
		}
		next := now.UTC().Add(time.Duration(sched.Minutes) * time.Minute).In(now.Location())
		return formatISO(next), false
	case "cron":
		cs, err := parseCron(sched.Expr)
		if err != nil {
			return "", false
		}
		// robfig Next is strictly after t; official anchors on the zone's wall clock.
		base := now.In(loc)
		n := cs.Next(base)
		if n.IsZero() {
			return "", false
		}
		return formatISO(n), false
	default:
		return "", false
	}
}

func OneshotPastGraceError(runAt string) error {
	return fmt.Errorf("Requested one-shot time %s is more than %ds in the past and cannot be scheduled.", runAt, OneshotGraceSeconds)
}

func ResumeOneshotPastError(runAt string) error {
	return fmt.Errorf("Cannot resume: one-shot time %s is in the past (grace window: %ds) and will never fire.", runAt, OneshotGraceSeconds)
}
