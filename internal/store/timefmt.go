package store

import (
	"math"
	"time"
)

const (
	epochMin = 0.0
	epochMax = 4_200_000_000.0
)

// CoerceEpoch is hermes_cli.timefmt.coerce_epoch.
func CoerceEpoch(v any) (float64, bool) {
	if v == nil {
		return 0, false
	}
	var ts float64
	switch x := v.(type) {
	case float64:
		ts = x
	case int64:
		ts = float64(x)
	case int:
		ts = float64(x)
	case time.Time:
		ts = float64(x.Unix()) + float64(x.Nanosecond())/1e9
	default:
		return 0, false
	}
	if math.IsNaN(ts) || ts < epochMin || ts > epochMax {
		return 0, false
	}
	return ts, true
}

// RelativeTime is hermes_cli.timefmt.relative_time, using now (local location).
func RelativeTime(ts any, now time.Time) string {
	epoch, ok := CoerceEpoch(ts)
	if !ok || epoch == 0 {
		// Python: `if not ts or coerce is None` — 0.0 is falsy, returns "?".
		return "?"
	}
	delta := now.Sub(time.Unix(int64(epoch), int64((epoch-math.Trunc(epoch))*1e9))).Seconds()
	if delta < 60 {
		return "just now"
	}
	if delta < 3600 {
		return itoa(int(delta/60)) + "m ago"
	}
	if delta < 86400 {
		return itoa(int(delta/3600)) + "h ago"
	}
	if delta < 172800 {
		return "yesterday"
	}
	if delta < 604800 {
		return itoa(int(delta/86400)) + "d ago"
	}
	t := time.Unix(int64(epoch), int64((epoch-math.Trunc(epoch))*1e9)).In(now.Location())
	return t.Format("2006-01-02")
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var neg bool
	if n < 0 {
		neg, n = true, -n
	}
	var b [16]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
