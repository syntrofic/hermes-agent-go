package plugins

import (
	"encoding/json"
	"strconv"
	"strings"
)

const defaultAutoUpdateCheckHours = 24.0

// InstallFingerprint is official _install_fingerprint (source/revision/pinned).
func InstallFingerprint(record map[string]any) map[string]any {
	if record == nil {
		return nil
	}
	pinned := false
	if b, ok := record["pinned"].(bool); ok && b {
		pinned = true
	}
	return map[string]any{
		"source":   record["source"],
		"revision": record["revision"],
		"pinned":   pinned,
	}
}

// CheckIntervalHours is official check_interval_hours over an injected config value.
// value=nil → default 24; unparseable → 24; negative → 0.
func CheckIntervalHours(value any) float64 {
	if value == nil {
		return defaultAutoUpdateCheckHours
	}
	switch v := value.(type) {
	case float64:
		if v < 0 {
			return 0
		}
		return v
	case float32:
		f := float64(v)
		if f < 0 {
			return 0
		}
		return f
	case int:
		if v < 0 {
			return 0
		}
		return float64(v)
	case int64:
		if v < 0 {
			return 0
		}
		return float64(v)
	case int32:
		if v < 0 {
			return 0
		}
		return float64(v)
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return defaultAutoUpdateCheckHours
		}
		if f < 0 {
			return 0
		}
		return f
	default:
		return defaultAutoUpdateCheckHours
	}
}

// AutoApplyEnabled is official auto_apply_enabled over an injected config value.
// Matches Python bool(value) for common JSON types only.
func AutoApplyEnabled(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case bool:
		return v
	case int:
		return v != 0
	case float64:
		return v != 0
	case string:
		return v != ""
	default:
		return value != nil
	}
}

// CheckDue is official check_due with explicit now / last-marker mtime.
// lastMtimeOK=false means marker missing → due (when interval > 0).
func CheckDue(now, intervalHours float64, lastMtime float64, lastMtimeOK bool) bool {
	if intervalHours <= 0 {
		return false
	}
	if !lastMtimeOK {
		return true
	}
	return (now - lastMtime) >= intervalHours*3600
}

// fingerprintsEqual compares install fingerprints for cached_git_updates.
func fingerprintsEqual(a, b map[string]any) bool {
	if a == nil || b == nil {
		return false
	}
	return fmtSprint(a["source"]) == fmtSprint(b["source"]) &&
		fmtSprint(a["revision"]) == fmtSprint(b["revision"]) &&
		boolish(a["pinned"]) == boolish(b["pinned"])
}

func fmtSprint(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return strings.TrimSpace(stringifyAny(v))
}

func boolish(v any) bool {
	b, _ := v.(bool)
	return b
}

func stringifyAny(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

// CachedGitUpdates is official cached_git_updates over fixture result rows +
// current install metadata (no disk read/write of results.json).
func CachedGitUpdates(resultRows []map[string]any, installMetadata map[string]map[string]any) map[string]string {
	out := map[string]string{}
	for _, row := range resultRows {
		if row == nil {
			continue
		}
		if klass, _ := row["class"].(string); klass != "git" {
			continue
		}
		avail, ok := row["update_available"].(bool)
		if !ok || !avail {
			continue
		}
		name, _ := row["name"].(string)
		if name == "" {
			continue
		}
		latest, _ := row["latest"].(string)
		if latest == "" {
			continue
		}
		meta := installMetadata[name]
		current := InstallFingerprint(meta)
		checked, _ := row["checked_install"].(map[string]any)
		if current == nil || boolish(current["pinned"]) {
			continue
		}
		if !fingerprintsEqual(current, checked) {
			continue
		}
		out[name] = latest
	}
	return out
}

// ParseCachedCheckResultsJSON parses a results.json fixture list (read-only).
func ParseCachedCheckResultsJSON(text string) ([]map[string]any, error) {
	var raw any
	if err := json.Unmarshal([]byte(text), &raw); err != nil {
		return nil, err
	}
	arr, ok := raw.([]any)
	if !ok {
		return nil, nil
	}
	var out []map[string]any
	for _, e := range arr {
		if m := asStringKeyedMap(e); m != nil && isMap(e) {
			out = append(out, m)
		}
	}
	return out, nil
}
