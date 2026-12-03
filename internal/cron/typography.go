package cron

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const overdueGraceSeconds = 15 * 60

func EmptyListMessage(profile string) string {
	return fmt.Sprintf("No scheduled jobs in profile '%s'.\nCreate one with 'hermes cron create ...' or the /cron command in chat.", profile)
}

func FormatBanner(title string) string {
	rule := strings.Repeat("─", 73)
	// official: "│" + 25 spaces + title.ljust(48) + "│"
	padded := title
	if n := utf8.RuneCountInString(title); n < 48 {
		padded += strings.Repeat(" ", 48-n)
	}
	return "\n" +
		"┌" + rule + "┐\n" +
		"│" + strings.Repeat(" ", 25) + padded + "│\n" +
		"└" + rule + "┘\n\n"
}

func EffectiveState(j Job) string {
	stored := strings.TrimSpace(j.State)
	if stored == "completed" || stored == "error" {
		return stored
	}
	if !j.Enabled {
		if stored == "paused" || j.PausedAt != nil {
			return "paused"
		}
		if stored != "" {
			return stored
		}
		return "paused"
	}
	if stored == "paused" || j.PausedAt != nil {
		return "scheduled"
	}
	if stored == "" {
		return "scheduled"
	}
	return stored
}

func stateBadge(j Job) string {
	switch EffectiveState(j) {
	case "paused":
		return "[paused]"
	case "completed":
		return "[completed]"
	default:
		if j.Enabled {
			return "[active]"
		}
		return "[disabled]"
	}
}

func FormatList(jobs []Job, profile string, showAll bool, now time.Time) string {
	visible := make([]Job, 0, len(jobs))
	for _, j := range jobs {
		if showAll || j.Enabled || EffectiveState(j) == "paused" {
			visible = append(visible, j)
		}
	}
	if len(visible) == 0 {
		return EmptyListMessage(profile) + "\n"
	}
	var b strings.Builder
	b.WriteString(FormatBanner(fmt.Sprintf("Scheduled Jobs (profile: %s)", profile)))
	for _, j := range visible {
		fmt.Fprintf(&b, "  %s %s\n", j.ID, stateBadge(j))
		for _, row := range jobRows(j, now) {
			label := row[0] + ":"
			fmt.Fprintf(&b, "    %-11s%s\n", label, row[1])
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func jobRows(j Job, now time.Time) [][2]string {
	name := j.Name
	if name == "" {
		name = "(unnamed)"
	}
	sched := j.ScheduleDisplay
	if sched == "" {
		sched = j.Schedule.Display
	}
	if sched == "" {
		sched = "?"
	}
	repeat := "∞"
	if j.Repeat.Times != nil {
		repeat = fmt.Sprintf("%d/%d", j.Repeat.Completed, *j.Repeat.Times)
	}
	nextLabel, nextVal := nextRunRow(j, now)
	deliver := j.Deliver
	if deliver == "" {
		deliver = "local"
	}
	rows := [][2]string{
		{"Name", name},
		{"Schedule", sched},
		{"Repeat", repeat},
		{nextLabel, nextVal},
		{"Deliver", deliver},
	}
	if len(j.Skills) > 0 {
		rows = append(rows, [2]string{"Skills", strings.Join(j.Skills, ", ")})
	}
	if s := JobScript(j); s != "" {
		rows = append(rows, [2]string{"Script", s})
	}
	mon := stringOrEmpty(j.MonitorScript)
	if mon == "" {
		mon = stringOrEmpty(j.MonitorURL)
	}
	if mon != "" {
		rows = append(rows, [2]string{"Monitor", mon + " (agent runs only on output change)"})
	}
	if j.NoAgent {
		rows = append(rows, [2]string{"Mode", "no-agent (script stdout delivered directly)"})
	}
	if tz := JobTimezone(j); tz != "" {
		rows = append(rows, [2]string{"Timezone", tz})
	}
	if j.GraceMinutes != nil {
		rows = append(rows, [2]string{"Grace", fmt.Sprintf("%v min", j.GraceMinutes)})
	}
	if wd := JobWorkdir(j); wd != "" {
		rows = append(rows, [2]string{"Workdir", wd})
	}
	return rows
}

func nextRunRow(j Job, now time.Time) (string, string) {
	stamp := JobNextRun(j)
	if stamp == "" {
		stamp = "?"
	}
	overdue := overdueSeconds(stamp, now)
	if overdue <= overdueGraceSeconds || !j.Enabled || EffectiveState(j) == "paused" || EffectiveState(j) == "completed" {
		return "Next run", stamp
	}
	return "Overdue", fmt.Sprintf("%s  (%s ago — the job has not fired; is the scheduler running?)", stamp, formatLateness(overdue))
}

func overdueSeconds(stamp string, now time.Time) float64 {
	t, err := parseISO(stamp, now.Location())
	if err != nil {
		return 0
	}
	return now.UTC().Sub(t.UTC()).Seconds()
}

func formatLateness(seconds float64) string {
	if seconds < 0 {
		seconds = 0
	}
	s := int(seconds)
	if s < 60 {
		return fmt.Sprintf("%ds", s)
	}
	minutes := s / 60
	hours, minutes := minutes/60, minutes%60
	days, hours := hours/24, hours%24
	var parts []string
	if days > 0 {
		parts = append(parts, fmt.Sprintf("%dd", days))
	}
	if hours > 0 {
		parts = append(parts, fmt.Sprintf("%dh", hours))
	}
	if minutes > 0 && days == 0 {
		parts = append(parts, fmt.Sprintf("%dm", minutes))
	}
	if len(parts) == 0 {
		return "0m"
	}
	return strings.Join(parts, " ")
}

func stringOrEmpty(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func FormatCreate(job Job) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Created job: %s\n", job.ID)
	fmt.Fprintf(&b, "  Name: %s\n  Schedule: %s\n", job.Name, job.ScheduleDisplay)
	if len(job.Skills) > 0 {
		fmt.Fprintf(&b, "  Skills: %s\n", strings.Join(job.Skills, ", "))
	}
	if s := JobScript(job); s != "" {
		fmt.Fprintf(&b, "  Script: %s\n", s)
	}
	if s := stringOrEmpty(job.MonitorScript); s != "" {
		fmt.Fprintf(&b, "  Monitor: %s (agent runs only on output change)\n", s)
	}
	if s := stringOrEmpty(job.MonitorURL); s != "" {
		fmt.Fprintf(&b, "  Monitor: %s (agent runs only on output change)\n", s)
	}
	if job.NoAgent {
		b.WriteString("  Mode: no-agent (script stdout delivered directly)\n")
	}
	if tz := JobTimezone(job); tz != "" {
		fmt.Fprintf(&b, "  Timezone: %s (schedule runs on this zone's wall clock)\n", tz)
	}
	if wd := JobWorkdir(job); wd != "" {
		fmt.Fprintf(&b, "  Workdir: %s\n", wd)
	}
	if !job.Enabled {
		b.WriteString("  Created PAUSED — resume to schedule, or explicitly run now.\n")
	} else {
		fmt.Fprintf(&b, "  Next run: %s\n", JobNextRun(job))
	}
	return b.String()
}

func FormatCreateError(err error) string {
	return fmt.Sprintf("Failed to create job: %s\n", err.Error())
}

func FormatAction(verb, name, ref string) string {
	if name == "" {
		name = ref
	}
	return fmt.Sprintf("%s job: %s (%s)\n", verb, name, ref)
}

func FormatActionError(action string, err error) string {
	return fmt.Sprintf("Failed to %s job: %s\n", action, err.Error())
}

func FormatResume(job Job, ref string) string {
	name := job.Name
	if name == "" {
		name = ref
	}
	out := fmt.Sprintf("Resumed job: %s (%s)\n", name, ref)
	if next := JobNextRun(job); next != "" {
		out += fmt.Sprintf("  Next run: %s\n", next)
	}
	return out
}
