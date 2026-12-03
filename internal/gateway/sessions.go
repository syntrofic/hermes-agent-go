package gateway

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// SessionActiveLine is official Sessions "Active:" typography for hermes status --full.
// Queries are read-only (query_only) and never create or migrate state.db.
func SessionActiveLine(hermesHome string) string {
	n, last, err := countActiveGatewaySessions(hermesHome)
	if err == nil {
		if n == 0 && !storeExists(hermesHome) {
			return sessionsJSONLine(hermesHome)
		}
		if n == 0 {
			// A state.db existed but had no active routing sessions: official still
			// reports 0 (it does not fall through to sessions.json when the reader opened).
			return "0"
		}
		_ = last
		return fmt.Sprintf("%d session(s)", n)
	}
	return sessionsJSONLine(hermesHome)
}

// SessionLastActivity is official "  Last activity:" value, or "" when omitted.
func SessionLastActivity(hermesHome string) string {
	n, last, err := countActiveGatewaySessions(hermesHome)
	if err != nil || n == 0 || last <= 0 {
		return ""
	}
	return relativeTime(last, time.Now())
}

func storeExists(hermesHome string) bool {
	st, err := os.Stat(filepath.Join(hermesHome, "state.db"))
	return err == nil && !st.IsDir()
}

func sessionsJSONLine(hermesHome string) string {
	path := filepath.Join(hermesHome, "sessions", "sessions.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return "0"
	}
	s := strings.TrimPrefix(string(raw), "\ufeff")
	var data any
	if err := json.Unmarshal([]byte(s), &data); err != nil {
		return "(error reading sessions file)"
	}
	m, ok := data.(map[string]any)
	if !ok {
		return "0"
	}
	n := 0
	for k := range m {
		if !strings.HasPrefix(k, "_") {
			n++
		}
	}
	if n == 0 {
		return "0"
	}
	return fmt.Sprintf("%d session(s)", n)
}

func countActiveGatewaySessions(hermesHome string) (int, float64, error) {
	path := filepath.Join(hermesHome, "state.db")
	if !storeExists(hermesHome) {
		return 0, 0, os.ErrNotExist
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return 0, 0, err
	}
	defer db.Close()
	if _, err := db.Exec(`PRAGMA query_only=ON`); err != nil {
		return 0, 0, err
	}
	// Official list_gateway_sessions: session_key present, latest started_at per
	// key, ended_at IS NULL. last_active is COALESCE(last_activity_at, started_at)
	// when those columns exist.
	q := `
SELECT COUNT(*), COALESCE(MAX(started_at), 0) FROM sessions
WHERE session_key IS NOT NULL AND TRIM(session_key) != ''
  AND ended_at IS NULL
  AND started_at = (
    SELECT MAX(s2.started_at) FROM sessions s2
    WHERE s2.session_key = sessions.session_key
  )`
	var n int
	var last float64
	if err := db.QueryRow(q).Scan(&n, &last); err != nil {
		// Column names may differ on a pre-migration file; fail closed to the
		// JSON fallback rather than mutating schema.
		return 0, 0, err
	}
	return n, last, nil
}

func relativeTime(ts float64, now time.Time) string {
	if ts <= 0 {
		return "?"
	}
	delta := now.Sub(time.Unix(int64(ts), 0))
	if delta < time.Minute {
		return "just now"
	}
	if delta < time.Hour {
		return fmt.Sprintf("%dm ago", int(delta.Minutes()))
	}
	if delta < 24*time.Hour {
		return fmt.Sprintf("%dh ago", int(delta.Hours()))
	}
	if delta < 48*time.Hour {
		return "yesterday"
	}
	if delta < 7*24*time.Hour {
		return fmt.Sprintf("%dd ago", int(delta.Hours()/24))
	}
	return time.Unix(int64(ts), 0).Format("2006-01-02")
}
