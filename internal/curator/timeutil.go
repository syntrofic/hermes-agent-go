package curator

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Now is the clock every curator path reads (datetime.now(UTC)); tests pin it.
var Now = func() time.Time { return time.Now().UTC() }

// isoformat is datetime.isoformat() for an aware datetime (microseconds only when non-zero).
func isoformat(t time.Time) string {
	s := t.Format("2006-01-02T15:04:05")
	if us := t.Nanosecond() / 1000; us != 0 {
		s += fmt.Sprintf(".%06d", us)
	}
	_, off := t.Zone()
	sign := "+"
	if off < 0 {
		sign, off = "-", -off
	}
	s += fmt.Sprintf("%s%02d:%02d", sign, off/3600, off/60%60)
	if off%60 != 0 {
		s += fmt.Sprintf(":%02d", off%60)
	}
	return s
}

func nowISO() string { return isoformat(Now()) }

var isoRE = regexp.MustCompile(`^(\d{4})-?(\d{2})-?(\d{2})(?:[T ](\d{2})(?::?(\d{2})(?::?(\d{2})(?:[.,](\d{1,9}))?)?)?)?(?:\s*(Z|[+-]\d{2}(?::?\d{2}(?::?\d{2}(?:\.\d{1,6})?)?)?))?$`)

// parseISO is datetime.fromisoformat(str(v)) with naive → UTC (None on TypeError/ValueError).
func parseISO(v any) (time.Time, bool) {
	s, ok := v.(string)
	if !ok {
		if v == nil {
			return time.Time{}, false
		}
		s = fmt.Sprint(v)
	}
	if s == "" {
		return time.Time{}, false
	}
	mm := isoRE.FindStringSubmatch(s)
	if mm == nil {
		return time.Time{}, false
	}
	atoi := func(x string) int { n, _ := strconv.Atoi(x); return n }
	y, mo, d := atoi(mm[1]), atoi(mm[2]), atoi(mm[3])
	h, mi, sec := atoi(mm[4]), atoi(mm[5]), atoi(mm[6])
	ns := 0
	if mm[7] != "" {
		frac := (mm[7] + "000000000")[:9]
		ns = atoi(frac)
		if len(mm[7]) > 6 {
			ns = ns / 1000 * 1000
		}
	}
	if mo < 1 || mo > 12 || d < 1 || d > 31 || h > 23 || mi > 59 || sec > 59 {
		return time.Time{}, false
	}
	loc := time.UTC
	if tz := mm[8]; tz != "" && tz != "Z" {
		sign := 1
		if tz[0] == '-' {
			sign = -1
		}
		parts := strings.Split(strings.ReplaceAll(tz[1:], ":", ""), ".")
		digits := parts[0]
		oh, om, os := atoi(digits[0:2]), 0, 0
		if len(digits) >= 4 {
			om = atoi(digits[2:4])
		}
		if len(digits) >= 6 {
			os = atoi(digits[4:6])
		}
		if oh > 23 || om > 59 {
			return time.Time{}, false
		}
		off := sign * (oh*3600 + om*60 + os)
		if off != 0 {
			loc = time.FixedZone("", off)
		}
	}
	t := time.Date(y, time.Month(mo), d, h, mi, sec, ns, loc)
	if t.Day() != d {
		return time.Time{}, false
	}
	return t, true
}

// fmtTS is hermes_cli.curator._fmt_ts: "never", the raw value when unparseable, else "<n><unit> ago".
func fmtTS(v any) string {
	if !truthy(v) {
		return "never"
	}
	t, ok := parseISO(v)
	if !ok {
		return strOr(v, "")
	}
	secs := int64(Now().Sub(t).Seconds())
	for _, u := range []struct {
		unit       string
		div, limit int64
	}{{"s", 1, 60}, {"m", 60, 3600}, {"h", 3600, 86400}} {
		if secs < u.limit {
			return fmt.Sprintf("%d%s ago", floorDiv(secs, u.div), u.unit)
		}
	}
	return fmt.Sprintf("%dd ago", floorDiv(secs, 86400))
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if (a%b != 0) && ((a < 0) != (b < 0)) {
		q--
	}
	return q
}
