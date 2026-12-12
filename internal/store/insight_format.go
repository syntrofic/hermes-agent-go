package store

import (
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

func insightNumber(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func insightDuration(seconds float64) string {
	minutes := seconds / 60
	hours := minutes / 60
	switch {
	case seconds < 60:
		return fmt.Sprintf("%.0fs", seconds)
	case minutes < 60:
		return fmt.Sprintf("%.0fm", minutes)
	case hours < 24:
		if m := int(math.Mod(minutes, 60)); m > 0 {
			return fmt.Sprintf("%dh %dm", int(hours), m)
		}
		return fmt.Sprintf("%dh", int(hours))
	default:
		return fmt.Sprintf("%.1fd", hours/24)
	}
}

// format_cost_label uses Decimal(str(amount)) and ties-to-even rounding,
// including the exact $0.00005 and $0.005 boundaries.
func insightCost(amount float64) string {
	if amount <= 0 {
		return "$0.00"
	}
	scale, width := int64(100), 2
	if amount < 0.01 {
		scale, width = 10000, 4
	}
	value, ok := new(big.Rat).SetString(strconv.FormatFloat(amount, 'g', -1, 64))
	if !ok {
		return "n/a"
	}
	value.Mul(value, big.NewRat(scale, 1))
	integer, remainder := new(big.Int), new(big.Int)
	integer.QuoRem(value.Num(), value.Denom(), remainder)
	cmp := remainder.Lsh(remainder, 1).Cmp(value.Denom())
	if cmp > 0 || cmp == 0 && integer.Bit(0) == 1 {
		integer.Add(integer, big.NewInt(1))
	}
	if integer.Sign() == 0 {
		return "~$<0.0001"
	}
	integer.QuoRem(integer, big.NewInt(scale), remainder)
	return fmt.Sprintf("~$%s.%0*d", integer.String(), width, remainder.Int64())
}

func insightDay(ts float64) string {
	if ts == 0 {
		return "?"
	}
	return time.Unix(int64(ts), 0).Local().Format("Jan 02")
}

func (r *Insights) notableSessions(rows []insightSession) {
	var longest *insightSession
	for i, s := range rows {
		if s.start != 0 && s.end != 0 && (longest == nil || s.end-s.start > longest.end-longest.start) {
			longest = &rows[i]
		}
	}
	add := func(s insightSession, label, value string) {
		r.Notable = append(r.Notable, InsightNotable{label, value, insightDay(s.start), fmt.Sprintf("%.16s", s.id)})
	}
	if longest != nil {
		add(*longest, "Longest session", insightDuration(longest.end-longest.start))
	}
	for _, metric := range []struct {
		label, unit string
		value       func(insightSession) int64
	}{
		{"Most messages", "msgs", func(s insightSession) int64 { return s.messages }},
		{"Most tokens", "tokens", func(s insightSession) int64 { return s.Input + s.Output }},
		{"Most tool calls", "calls", func(s insightSession) int64 { return s.tools }},
	} {
		best := rows[0]
		for _, s := range rows[1:] {
			if metric.value(s) > metric.value(best) {
				best = s
			}
		}
		if n := metric.value(best); n > 0 {
			value := strconv.FormatInt(n, 10)
			if metric.unit == "tokens" {
				value = insightNumber(n)
			}
			add(best, metric.label, value+" "+metric.unit)
		}
	}
}

func (r *Insights) costLines(estimated, included, unknown string) []string {
	var parts []string
	if r.Estimated > 0 {
		parts = append(parts, fmt.Sprintf(estimated, insightCost(r.Estimated)))
	}
	if r.Included > 0 {
		parts = append(parts, fmt.Sprintf(included, r.Included))
	}
	if r.Unknown > 0 {
		parts = append(parts, fmt.Sprintf(unknown, r.Unknown))
	}
	return parts
}

var insightDayNames = [7]string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}

func insightHour(hr int) string {
	value := hr % 12
	if value == 0 {
		value = 12
	}
	if hr < 12 {
		return fmt.Sprintf("%dAM", value)
	}
	return fmt.Sprintf("%dPM", value)
}

func (r *Insights) peakHours() []int {
	var hours []int
	for i, n := range r.Hours {
		if n > 0 {
			hours = append(hours, i)
		}
	}
	sort.SliceStable(hours, func(i, j int) bool { return r.Hours[hours[i]] > r.Hours[hours[j]] })
	return hours[:min(len(hours), 5)]
}

// Terminal is agent.insights.InsightsEngine.format_terminal. The command
// adds print()'s final newline.
func (r *Insights) Terminal() string {
	if r.Sessions == 0 {
		source := ""
		if r.Source != "" {
			source = " (source: " + r.Source + ")"
		}
		return fmt.Sprintf("  No sessions found in the last %d days%s.", r.Days, source)
	}
	var out strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&out, format+"\n", args...) }
	section := func(name string) { line("  %s\n  %s", name, strings.Repeat("─", 56)) }
	period := fmt.Sprintf("Last %d days", r.Days)
	if r.Source != "" {
		period += " (" + r.Source + ")"
	}
	padding := max(0, 56-utf8.RuneCountInString(period))
	line("\n  ╔══════════════════════════════════════════════════════════╗")
	line("  ║                    📊 Hermes Insights                    ║")
	line("  ║%s %s %s║", strings.Repeat(" ", padding/2), period, strings.Repeat(" ", padding-padding/2))
	line("  ╚══════════════════════════════════════════════════════════╝\n")
	if r.First != 0 && r.Last != 0 {
		line("  Period: %s — %s\n", time.Unix(int64(r.First), 0).Local().Format("Jan 02, 2006"), time.Unix(int64(r.Last), 0).Local().Format("Jan 02, 2006"))
	}
	section("📋 Overview")
	line("  Sessions:          %-12d  Messages:        %s", r.Sessions, insightNumber(r.Messages))
	line("  Tool calls:        %-12s  User messages:   %s", insightNumber(r.ToolCalls), insightNumber(r.UserMessages))
	line("  Input tokens:      %-12s  Output tokens:   %s", insightNumber(r.Usage.Input), insightNumber(r.Usage.Output))
	line("  Total tokens:      %s", insightNumber(r.Usage.total()))
	if r.Duration > 0 {
		line("  Active time:       ~%-11s  Avg session:     ~%s", insightDuration(r.Duration), insightDuration(r.AvgDuration))
	}
	line("  Avg msgs/session:  %.1f\n", float64(r.Messages)/float64(r.Sessions))
	cost := r.costLines("  Estimated:          %s", "  Included:           %d session(s) (subscription — no provider invoice)", "  Unknown:            %d session(s) (no pricing data)")
	if len(cost) > 0 {
		section("💰 Cost")
		line("%s\n", strings.Join(cost, "\n"))
	}
	if len(r.Models) > 0 {
		section("🤖 Models Used")
		line("  %-30s %8s %12s", "Model", "Sessions", "Tokens")
		for _, m := range r.Models {
			line("  %-30.28s %8d %12s", m.Name, m.Sessions, insightNumber(m.Usage.total()))
		}
		line("")
	}
	if len(r.Platforms) > 1 || len(r.Platforms) == 1 && r.Platforms[0].Name != "cli" {
		section("📱 Platforms")
		line("  %-14s %8s %10s %14s", "Platform", "Sessions", "Messages", "Tokens")
		for _, p := range r.Platforms {
			line("  %-14s %8d %10s %14s", p.Name, p.Sessions, insightNumber(p.Messages), insightNumber(p.Usage.total()))
		}
		line("")
	}
	if len(r.Tools) > 0 {
		section("🔧 Top Tools")
		line("  %-28s %8s %8s", "Tool", "Calls", "%")
		for _, t := range r.Tools[:min(len(r.Tools), 15)] {
			line("  %-28s %8s %7.1f%%", t.Name, insightNumber(int64(t.Count)), t.Percentage)
		}
		if len(r.Tools) > 15 {
			line("  ... and %d more tools", len(r.Tools)-15)
		}
		line("")
	}
	if len(r.Skills) > 0 {
		section("🧠 Top Skills")
		line("  %-28s %7s %7s %11s", "Skill", "Loads", "Edits", "Last used")
		for _, s := range r.Skills[:min(len(r.Skills), 10)] {
			date := "—"
			if s.LastUsed != 0 {
				date = insightDay(s.LastUsed)
			}
			line("  %-28.28s %7s %7s %11s", s.Name, insightNumber(int64(s.Loads)), insightNumber(int64(s.Edits)), date)
		}
		line("  Distinct skills: %d  Loads: %s  Edits: %s\n", len(r.Skills), insightNumber(int64(r.SkillLoads)), insightNumber(int64(r.SkillEdits)))
	}
	section("📅 Activity Patterns")
	peak := 0
	for _, n := range r.Weekdays {
		peak = max(peak, n)
	}
	for i, n := range r.Weekdays {
		width := 0
		if n > 0 {
			width = max(1, int(float64(n)/float64(peak)*15))
		}
		line("  %s  %-15s %d", insightDayNames[i], strings.Repeat("█", width), n)
	}
	line("")
	var labels []string
	for _, hr := range r.peakHours() {
		labels = append(labels, fmt.Sprintf("%s (%d)", insightHour(hr), r.Hours[hr]))
	}
	if len(labels) > 0 {
		line("  Peak hours: %s", strings.Join(labels, ", "))
	}
	if r.ActiveDays > 0 {
		line("  Active days: %d", r.ActiveDays)
	}
	if r.Streak > 1 {
		line("  Best streak: %d consecutive days", r.Streak)
	}
	line("")
	if len(r.Notable) > 0 {
		section("🏆 Notable Sessions")
		for _, s := range r.Notable {
			line("  %-20s %-18s (%s, %s)", s.Label, s.Value, s.Date, s.ID)
		}
		line("")
	}
	return strings.TrimSuffix(out.String(), "\n")
}

// Gateway renders the shorter message used by the /insights slash command.
func (r *Insights) Gateway() string {
	if r.Sessions == 0 {
		return fmt.Sprintf("No sessions found in the last %d days.", r.Days)
	}
	var out strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&out, format+"\n", args...) }
	line("📊 **Hermes Insights** — Last %d days\n", r.Days)
	line("**Sessions:** %d | **Messages:** %s | **Tool calls:** %s", r.Sessions, insightNumber(r.Messages), insightNumber(r.ToolCalls))
	line("**Tokens:** %s (in: %s / out: %s)", insightNumber(r.Usage.total()), insightNumber(r.Usage.Input), insightNumber(r.Usage.Output))
	if r.Duration > 0 {
		line("**Active time:** ~%s | **Avg session:** ~%s", insightDuration(r.Duration), insightDuration(r.AvgDuration))
	}
	line("")
	if cost := r.costLines("%s estimated", "%d included (subscription)", "%d unknown"); len(cost) > 0 {
		line("**Cost:** %s\n", strings.Join(cost, " | "))
	}
	if len(r.Models) > 0 {
		line("**🤖 Models:**")
		for _, m := range r.Models[:min(len(r.Models), 5)] {
			line("  %.25s — %d sessions, %s tokens", m.Name, m.Sessions, insightNumber(m.Usage.total()))
		}
		line("")
	}
	if len(r.Platforms) > 1 {
		line("**📱 Platforms:**")
		for _, p := range r.Platforms {
			line("  %s — %d sessions, %s msgs", p.Name, p.Sessions, insightNumber(p.Messages))
		}
		line("")
	}
	if len(r.Tools) > 0 {
		line("**🔧 Top Tools:**")
		for _, t := range r.Tools[:min(len(r.Tools), 8)] {
			line("  %s — %s calls (%.1f%%)", t.Name, insightNumber(int64(t.Count)), t.Percentage)
		}
		line("")
	}
	if len(r.Skills) > 0 {
		line("**🧠 Top Skills:**")
		for _, s := range r.Skills[:min(len(r.Skills), 5)] {
			suffix := ""
			if s.LastUsed != 0 {
				suffix = ", last used " + insightDay(s.LastUsed)
			}
			line("  %s — %s loads, %s edits%s", s.Name, insightNumber(int64(s.Loads)), insightNumber(int64(s.Edits)), suffix)
		}
		line("")
	}
	day, hour := 0, 0
	for i, n := range r.Weekdays {
		if n > r.Weekdays[day] {
			day = i
		}
	}
	for i, n := range r.Hours {
		if n > r.Hours[hour] {
			hour = i
		}
	}
	line("**📅 Busiest:** %ss (%d sessions), %s (%d sessions)", insightDayNames[day], r.Weekdays[day], insightHour(hour), r.Hours[hour])
	if r.ActiveDays > 0 {
		line("**Active days:** %d", r.ActiveDays)
	}
	if r.Streak > 1 {
		line("**Best streak:** %d consecutive days", r.Streak)
	}
	return strings.TrimSuffix(out.String(), "\n")
}
