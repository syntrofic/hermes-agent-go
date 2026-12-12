// Package accountusage renders the account-limits block shared by hermes usage
// and the REPL. The public document is deliberately independent of raw responses.
package accountusage

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

type Window struct {
	Label       string
	Used        float64
	Reset       time.Time
	Detail      string
	ModelScoped bool
}
type Snapshot struct {
	Provider, Source, Plan, Unavailable string
	Fetched                             time.Time
	Windows                             []Window
	Details                             []string
}

func optional(s string) any {
	if s == "" {
		return nil
	}
	return s
}
func iso(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	if t.Nanosecond()/1000 != 0 {
		return t.Format("2006-01-02T15:04:05.000000-07:00")
	}
	return t.Format("2006-01-02T15:04:05-07:00")
}

func (s Snapshot) JSON() string {
	doc := pyval.NewMap()
	doc.Set("provider", s.Provider)
	doc.Set("source", s.Source)
	doc.Set("title", "Account limits")
	doc.Set("plan", optional(s.Plan))
	doc.Set("fetched_at", iso(s.Fetched.UTC()))
	windows := make([]any, 0, len(s.Windows))
	for _, v := range s.Windows {
		w := pyval.NewMap()
		w.Set("label", v.Label)
		w.Set("used_percent", v.Used)
		w.Set("resets_at", iso(v.Reset))
		w.Set("detail", optional(v.Detail))
		windows = append(windows, w)
	}
	doc.Set("windows", windows)
	details := make([]any, 0, len(s.Details))
	for _, d := range s.Details {
		details = append(details, d)
	}
	doc.Set("details", details)
	doc.Set("unavailable_reason", optional(s.Unavailable))
	var text strings.Builder
	for _, r := range oauth.JSONIndent2(doc) {
		if r < 127 {
			text.WriteRune(r)
			continue
		}
		for _, part := range utf16.Encode([]rune{r}) {
			fmt.Fprintf(&text, "\\u%04x", part)
		}
	}
	return text.String()
}

func resetLabel(t, now time.Time) string {
	stamp := " (" + t.Local().Format("2006-01-02 15:04 MST") + ")"
	seconds := int(t.Sub(now) / time.Second)
	h, m := seconds/3600, seconds%3600/60
	switch {
	case seconds <= 0:
		return "now" + stamp
	case h >= 24:
		return fmt.Sprintf("in %dd %dh", h/24, h%24) + stamp
	case h > 0:
		return fmt.Sprintf("in %dh %dm", h, m) + stamp
	default:
		return fmt.Sprintf("in %dm", m) + stamp
	}
}
func (s Snapshot) Render(now time.Time) string {
	head := "Provider: " + s.Provider
	if s.Plan != "" {
		head += " (" + s.Plan + ")"
	}
	lines := []string{"📈 Account limits", head}
	for _, w := range s.Windows {
		line := fmt.Sprintf("%s: %.0f%% remaining (%.0f%% used)", w.Label, max(0.0, math.RoundToEven(100-w.Used)), max(0.0, math.RoundToEven(w.Used)))
		if !w.Reset.IsZero() {
			line += " • resets " + resetLabel(w.Reset, now)
		} else if w.Detail != "" {
			line += " • " + w.Detail
		}
		lines = append(lines, line)
	}
	lines = append(lines, s.Details...)
	if s.Unavailable != "" {
		lines = append(lines, "Unavailable: "+s.Unavailable)
	}
	return strings.Join(lines, "\n")
}

type object = map[string]any

func child(m object, k string) object { x, _ := m[k].(object); return x }
func number(v any) (float64, bool) {
	f, ok := v.(float64)
	return f, ok && !math.IsNaN(f) && !math.IsInf(f, 0)
}
func numeric(v any) (float64, bool) {
	if s, ok := v.(string); ok {
		f, e := strconv.ParseFloat(s, 64)
		if e != nil {
			return 0, false
		}
		v = f
	}
	return number(v)
}
func cleanText(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s))
}
func titleSlug(v any) string {
	starts := true
	return strings.Map(func(r rune) rune {
		if r == '_' || r == '-' {
			r = ' '
		}
		start := starts
		starts = !unicode.IsLetter(r)
		if start {
			return unicode.ToTitle(r)
		}
		return unicode.ToLower(r)
	}, cleanText(v))
}
func resetAt(v any) time.Time {
	if f, ok := number(v); ok && f >= -62135596800 && f < 253402300800 {
		whole, frac := math.Modf(f)
		return time.Unix(int64(whole), int64(math.RoundToEven(frac*1e6))*1000).UTC()
	}
	text := cleanText(v)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02 15:04:05Z07:00", "2006-01-02 15:04:05", "2006-01-02"} {
		if t, e := time.Parse(layout, text); e == nil {
			return t
		}
	}
	return time.Time{}
}
func codexSnapshot(doc object) Snapshot {
	s := Snapshot{Provider: "openai-codex", Source: "usage_api", Plan: titleSlug(doc["plan_type"])}
	limits := child(doc, "rate_limit")
	for i, k := range []string{"primary_window", "secondary_window"} {
		row := child(limits, k)
		used, ok := numeric(row["used_percent"])
		if !ok {
			continue
		}
		label := []string{"Session", "Weekly"}[i]
		seconds, _ := number(row["limit_window_seconds"])
		switch int(seconds) {
		case 18000:
			label = "Session"
		case 604800:
			label = "Weekly"
		}
		s.Windows = append(s.Windows, Window{Label: label, Used: used, Reset: resetAt(row["reset_at"])})
	}
	if n, ok := number(child(doc, "rate_limit_reset_credits")["available_count"]); ok && int(n) > 0 {
		plural := "s"
		if int(n) == 1 {
			plural = ""
		}
		s.Details = append(s.Details, fmt.Sprintf("You have %d reset%s banked - use /usage reset to activate", int(n), plural))
	}
	credits := child(doc, "credits")
	if credits["has_credits"] == true {
		if b, ok := number(credits["balance"]); ok {
			s.Details = append(s.Details, fmt.Sprintf("Credits balance: $%.2f", b))
		} else if credits["unlimited"] == true {
			s.Details = append(s.Details, "Credits balance: unlimited")
		}
	}
	return s
}

func anthropicSnapshot(doc object) Snapshot {
	s := Snapshot{Provider: "anthropic", Source: "oauth_usage_api"}
	for i, pair := range [][2]string{{"five_hour", "Current session"}, {"seven_day", "Current week"}, {"seven_day_opus", "Opus week"}, {"seven_day_sonnet", "Sonnet week"}} {
		row := child(doc, pair[0])
		used, ok := numeric(row["utilization"])
		if !ok {
			continue
		}
		if used <= 1 {
			used *= 100
		}
		s.Windows = append(s.Windows, Window{Label: pair[1], Used: used, Reset: resetAt(row["resets_at"]), ModelScoped: i >= 2})
	}
	extra := child(doc, "extra_usage")
	used, u := number(extra["used_credits"])
	limit, l := number(extra["monthly_limit"])
	if extra["is_enabled"] == true && u && l {
		curr := cleanText(extra["currency"])
		if curr == "" {
			curr = "USD"
		}
		s.Details = []string{fmt.Sprintf("Extra usage: %.2f / %.2f %s", used, limit, curr)}
	}
	return s
}
func openrouterSnapshot(credits, key object) Snapshot {
	total, _ := numeric(credits["total_credits"])
	spent, _ := numeric(credits["total_usage"])
	s := Snapshot{Provider: "openrouter", Source: "credits_api", Details: []string{fmt.Sprintf("Credits balance: $%.2f", max(0.0, total-spent))}}
	limit, l := number(key["limit"])
	remaining, r := number(key["limit_remaining"])
	if l && r && limit > 0 && remaining >= 0 && remaining <= limit {
		detail := fmt.Sprintf("$%.2f of $%.2f remaining", remaining, limit)
		if reset := cleanText(key["limit_reset"]); reset != "" {
			detail += " • resets " + reset
		}
		s.Windows = []Window{{Label: "API key quota", Used: (limit - remaining) / limit * 100, Detail: detail}}
	}
	if usage, ok := number(key["usage"]); ok {
		detail := fmt.Sprintf("API key usage: $%.2f total", usage)
		for _, pair := range [][2]string{{"usage_daily", "today"}, {"usage_weekly", "this week"}, {"usage_monthly", "this month"}} {
			if v, ok := number(key[pair[0]]); ok && v > 0 {
				detail += fmt.Sprintf(" • $%.2f %s", v, pair[1])
			}
		}
		s.Details = append(s.Details, detail)
	}
	return s
}
