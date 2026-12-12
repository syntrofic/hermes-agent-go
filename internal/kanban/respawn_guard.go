package kanban

import (
	"database/sql"
	"encoding/json"
	"os"
	"regexp"
	"strconv"
	"strings"
)

var respawnBlockerRE = regexp.MustCompile(`(?i)\b(quota|rate[\s_\-]?limit|429|403|` +
	`auth|authenticat(?:e|es|ed|ing|ion)|authoriz(?:e|es|ed|ing|ation)|` +
	`authoris(?:e|es|ed|ing|ation)|authz|` +
	`unauthorized|forbidden|billing|subscription|` +
	`access[\s_]denied|permission[\s_]denied|` +
	`invalid[\s_]api[\s_]key)\b`)

const (
	respawnGuardSuccessWindow = 3600
	respawnGuardPRWindow      = 86400
	defaultRateLimitCooldown   = 300
)

var respawnGuardPRURLRE = regexp.MustCompile(`(?i)https?://github\.com/[^/\s]+/[^/\s]+/pull/\d+`)

var stampingOutcomes = map[string]bool{
	"spawn_failed": true, "timed_out": true, "gave_up": true,
}

// CheckRespawnGuard is official check_respawn_guard. Returns reason or "".
func CheckRespawnGuard(db *sql.DB, taskID, lane string) (string, error) {
	var stamp sql.NullString
	err := db.QueryRow(`SELECT last_failure_error FROM tasks WHERE id = ?`, taskID).Scan(&stamp)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	now := nowUnix()
	rlCooldown := resolveRateLimitCooldownSeconds()

	var outcome, meta, runErr sql.NullString
	var endedAt any
	err = db.QueryRow(`
		SELECT outcome, ended_at, metadata, error FROM task_runs
		WHERE task_id = ? AND ended_at IS NOT NULL
		ORDER BY ended_at DESC, id DESC LIMIT 1`, taskID,
	).Scan(&outcome, &endedAt, &meta, &runErr)
	var latest *endedRun
	if err == nil {
		latest = &endedRun{
			Outcome: nullStrVal(outcome),
			EndedAt: toEpochAny(endedAt),
			Meta:    nullStrVal(meta),
			Error:   nullStrVal(runErr),
		}
	} else if err != sql.ErrNoRows {
		return "", err
	}

	infrastructure := latest != nil && latest.Outcome == "spawn_failed" && metaInfrastructure(latest.Meta)
	if infrastructure && rlCooldown > 0 && latest.EndedAt != nil && now-*latest.EndedAt < int64(rlCooldown) {
		return "infrastructure_cooldown", nil
	}
	if latest != nil && latest.Outcome == "rate_limited" {
		if rlCooldown <= 0 {
			return "", nil
		}
		if latest.EndedAt != nil && now-*latest.EndedAt < int64(rlCooldown) {
			return "rate_limit_cooldown", nil
		}
		return "", nil
	}

	var stampPtr *string
	if stamp.Valid {
		s := stamp.String
		stampPtr = &s
	}
	errText := blockerEvidence(stampPtr, latest)
	latestOutcome := ""
	if latest != nil {
		latestOutcome = latest.Outcome
	}
	if errText != "" && latestOutcome != "crashed" && !infrastructure && respawnBlockerRE.MatchString(errText) {
		return "blocker_auth", nil
	}
	if lane == "review" {
		return "", nil
	}

	success := maxEpochSince(db, "task_runs", taskID, now-respawnGuardSuccessWindow, `AND outcome = 'completed'`, false, nil)
	if success != nil {
		if !anyEpochSince(db, "task_events", taskID, *success, `AND kind IN ('status', 'promoted', 'unblocked', 'reclaimed')`, false, nil) {
			return "recent_success", nil
		}
	}

	prTimes := epochsMatchingComments(db, taskID, now-respawnGuardPRWindow)
	if len(prTimes) > 0 {
		maxPR := prTimes[0]
		for _, t := range prTimes[1:] {
			if t > maxPR {
				maxPR = t
			}
		}
		if anyHandoffAfter(db, taskID, maxPR) {
			return "", nil
		}
		return "active_pr", nil
	}
	return "", nil
}

type endedRun struct {
	Outcome string
	EndedAt *int64
	Meta    string
	Error   string
}

func resolveRateLimitCooldownSeconds() int {
	if v := strings.TrimSpace(os.Getenv("HERMES_KANBAN_RATE_LIMIT_COOLDOWN_SECONDS")); v != "" {
		n, err := strconv.Atoi(v)
		if err == nil {
			return n
		}
	}
	return defaultRateLimitCooldown
}

func metaInfrastructure(meta string) bool {
	if meta == "" {
		return false
	}
	var m map[string]any
	if json.Unmarshal([]byte(meta), &m) != nil {
		return false
	}
	return pyTruthy(m["infrastructure"])
}

func blockerEvidence(stamp *string, latest *endedRun) string {
	if stamp == nil {
		return ""
	}
	if latest == nil {
		return *stamp
	}
	if latest.Error != "" {
		return latest.Error
	}
	if stampingOutcomes[latest.Outcome] {
		return *stamp
	}
	return ""
}

func nullStrVal(ns sql.NullString) string {
	if ns.Valid {
		return ns.String
	}
	return ""
}

func toEpochAny(v any) *int64 {
	switch t := v.(type) {
	case nil:
		return nil
	case int64:
		return &t
	case float64:
		i := int64(t)
		return &i
	case []byte:
		return toEpochAny(string(t))
	case string:
		if t == "" {
			return nil
		}
		if n, err := strconv.ParseInt(t, 10, 64); err == nil {
			return &n
		}
		return nil
	default:
		return nil
	}
}

func maxEpochSince(db *sql.DB, table, taskID string, since int64, where string, strict bool, unreadable *int64) *int64 {
	var max *int64
	for _, t := range epochsSince(db, table, taskID, since, where, strict, unreadable, "") {
		if max == nil || t > *max {
			tt := t
			max = &tt
		}
	}
	return max
}

func anyEpochSince(db *sql.DB, table, taskID string, since int64, where string, strict bool, unreadable *int64) bool {
	return len(epochsSince(db, table, taskID, since, where, strict, unreadable, "")) > 0
}

func epochsSince(db *sql.DB, table, taskID string, since int64, where string, strict bool, unreadable *int64, extraCols string) []int64 {
	col := map[string]string{"task_runs": "ended_at", "task_events": "created_at", "task_comments": "created_at"}[table]
	op := ">="
	if strict {
		op = ">"
	}
	q := `SELECT ` + col + extraCols + ` FROM ` + table + ` WHERE task_id = ? ` + where + ` AND ` + col + ` ` + op + ` ?`
	rows, err := db.Query(q, taskID, since)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var raw any
		if err := rows.Scan(&raw); err != nil {
			continue
		}
		t := toEpochAny(raw)
		if t == nil {
			t = unreadable
		}
		if t != nil && ((!strict && *t >= since) || (strict && *t > since)) {
			out = append(out, *t)
		}
	}
	return out
}

func epochsMatchingComments(db *sql.DB, taskID string, since int64) []int64 {
	now := nowUnix()
	rows, err := db.Query(`SELECT created_at, body FROM task_comments WHERE task_id = ? AND created_at >= ?`, taskID, since)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var raw any
		var body sql.NullString
		if err := rows.Scan(&raw, &body); err != nil {
			continue
		}
		t := toEpochAny(raw)
		if t == nil {
			t = &now // fail closed: unreadable time counts as now
		}
		if *t >= since && body.Valid && respawnGuardPRURLRE.MatchString(body.String) {
			out = append(out, *t)
		}
	}
	return out
}

func anyHandoffAfter(db *sql.DB, taskID string, since int64) bool {
	rows, err := db.Query(`
		SELECT kind, payload FROM task_events
		WHERE task_id = ? AND created_at > ? AND kind IN ('assigned', 'changes_requested', 'review_reopened')`,
		taskID, since)
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var payload sql.NullString
		if err := rows.Scan(&kind, &payload); err != nil {
			continue
		}
		if isHandoffEvent(kind, nullStrVal(payload)) {
			return true
		}
	}
	return false
}

func isHandoffEvent(kind, payload string) bool {
	if kind != "assigned" {
		return true
	}
	var data map[string]any
	if payload == "" || json.Unmarshal([]byte(payload), &data) != nil || data == nil {
		return false
	}
	if src, _ := data["source"].(string); src == "kanban.default_assignee" {
		return false
	}
	to, _ := data["assignee"].(string)
	_, hasFrom := data["from"]
	return to != "" && hasFrom && data["from"] != to
}
