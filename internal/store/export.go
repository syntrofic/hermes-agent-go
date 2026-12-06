package store

import (
	"database/sql"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Session export column order matches session.as_dict() / sqlite table order.
var sessionExportCols = []string{
	"id", "runtime_revision", "runtime_generation", "source", "created_source", "user_id",
	"session_key", "chat_id", "chat_type", "thread_id", "display_name", "origin_json",
	"expiry_finalized", "model", "model_config", "system_prompt", "system_prompt_hash",
	"parent_session_id", "started_at", "ended_at", "end_reason", "message_count",
	"tool_call_count", "input_tokens", "output_tokens", "cache_read_tokens",
	"cache_write_tokens", "reasoning_tokens", "cwd", "git_branch", "git_repo_root",
	"git_metadata_generation", "billing_provider", "billing_base_url", "billing_mode",
	"estimated_cost_usd", "actual_cost_usd", "cost_status", "cost_source", "pricing_version",
	"title", "title_source", "last_activity_at", "last_activity_description",
	"last_activity_provenance", "api_call_count", "handoff_state", "handoff_platform",
	"handoff_error", "compression_failure_cooldown_until", "compression_failure_error",
	"compression_fallback_streak", "compression_ineffective_count",
	"compression_recovery_deadline", "compression_overload_streak", "profile_name",
	"transport_profile", "rewind_count", "archived", "auto_archived", "pinned", "hidden",
	"last_read_at", "tool_names", "transcript_revision", "prompt_cache_clock",
}

var messageExportCols = []string{
	"id", "session_id", "role", "content", "tool_call_id", "tool_calls", "tool_name",
	"effect_disposition", "timestamp", "token_count", "finish_reason", "reasoning",
	"reasoning_content", "reasoning_details", "codex_reasoning_items", "codex_message_items",
	"platform_message_id", "observed", "active", "compacted", "api_content",
	"display_kind", "display_metadata", "message_uid", "absorbed_message_uids",
	"tool_call_uids", "tool_call_uid",
}

// ResolveID is sessions.resolve_id: exact id, else a unique prefix.
func (db *DB) ResolveID(ref string) (string, bool, error) {
	if ref == "" {
		return "", false, nil
	}
	var id string
	err := db.SQL.QueryRow(`SELECT id FROM sessions WHERE id = ?`, ref).Scan(&id)
	if err == nil {
		return id, true, nil
	}
	if err != sql.ErrNoRows {
		return "", false, err
	}
	rows, err := db.SQL.Query(`SELECT id FROM sessions WHERE id LIKE ? ESCAPE '\' ORDER BY started_at DESC LIMIT 2`, escapeLike(ref)+"%")
	if err != nil {
		return "", false, err
	}
	defer rows.Close()
	var matches []string
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			return "", false, err
		}
		matches = append(matches, m)
	}
	if len(matches) == 1 {
		return matches[0], true, rows.Err()
	}
	return "", false, rows.Err()
}

// ExportSessionJSON builds the legacy export dict for one session (jsonl object, no trailing newline).
// includeLastActive is true for bare export_all (the field is omitted on single-session export_session).
func (db *DB) ExportSessionJSON(id string, includeLastActive bool) (string, error) {
	m, err := db.exportSession(id, includeLastActive)
	if err != nil {
		return "", err
	}
	if m == nil {
		return "", nil
	}
	return pyval.JSONDumps(m), nil
}

// lastActiveSQL is the official recency expression over a sessions row aliased as s.
const lastActiveSQL = `COALESCE(
		(SELECT MAX(_v.v) FROM (
			SELECT s.last_activity_at AS v
			UNION ALL
			SELECT MAX(m.timestamp) FROM messages m INDEXED BY idx_messages_session
			 WHERE m.session_id = s.id AND m.timestamp BETWEEN 0 AND 4200000000.0
		) _v WHERE _v.v BETWEEN 0 AND 4200000000.0),
		CASE WHEN s.started_at BETWEEN 0 AND 4200000000.0 THEN s.started_at END
	)`

func (db *DB) sessionLastActive(id string) (any, error) {
	var v sql.NullFloat64
	err := db.SQL.QueryRow(`SELECT `+lastActiveSQL+` FROM sessions s WHERE s.id = ?`, id).Scan(&v)
	if err != nil {
		return nil, err
	}
	if !v.Valid {
		return nil, nil
	}
	return v.Float64, nil
}

// ListExportIDs is the bare-export session order (last_active DESC, started_at DESC, id DESC).
func (db *DB) ListExportIDs() ([]string, error) {
	lastActive := `COALESCE(
		(SELECT MAX(_v.v) FROM (
			SELECT s.last_activity_at AS v
			UNION ALL
			SELECT MAX(m.timestamp) FROM messages m INDEXED BY idx_messages_session
			 WHERE m.session_id = s.id AND m.timestamp BETWEEN 0 AND 4200000000.0
		) _v WHERE _v.v BETWEEN 0 AND 4200000000.0),
		CASE WHEN s.started_at BETWEEN 0 AND 4200000000.0 THEN s.started_at END
	)`
	rows, err := db.SQL.Query(`SELECT s.id FROM sessions s ORDER BY ` + lastActive + ` DESC, s.started_at DESC, s.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (db *DB) exportSession(id string, includeLastActive bool) (*pyval.Map, error) {
	sel := "SELECT " + strings.Join(sessionExportCols, ", ") + " FROM sessions WHERE id = ?"
	row := db.SQL.QueryRow(sel, id)
	vals := make([]any, len(sessionExportCols))
	ptrs := make([]any, len(sessionExportCols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := row.Scan(ptrs...); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	sess := pyval.NewMap()
	for i, col := range sessionExportCols {
		sess.Set(col, sqlToPy(vals[i]))
	}
	if includeLastActive {
		la, err := db.sessionLastActive(id)
		if err != nil {
			return nil, err
		}
		if la != nil {
			sess.Set("last_active", sqlToPy(la))
		}
	}
	msgs, err := db.exportMessages(id)
	if err != nil {
		return nil, err
	}
	sess.Set("messages", msgs)
	sess.Set("timings", exportTimings(msgs, id))
	return sess, nil
}

func (db *DB) exportMessages(sessionID string) ([]any, error) {
	// Bare jsonl export uses include_inactive=True (every stored row).
	sel := "SELECT " + strings.Join(messageExportCols, ", ") +
		" FROM messages WHERE session_id = ? ORDER BY timestamp, id"
	rows, err := db.SQL.Query(sel, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []any
	for rows.Next() {
		vals := make([]any, len(messageExportCols))
		ptrs := make([]any, len(messageExportCols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		m := pyval.NewMap()
		for i, col := range messageExportCols {
			m.Set(col, sqlToPy(vals[i]))
		}
		out = append(out, m)
	}
	if out == nil {
		out = []any{}
	}
	return out, rows.Err()
}

func sqlToPy(v any) any {
	if v == nil {
		return nil
	}
	switch x := v.(type) {
	case []byte:
		return string(x)
	case int64:
		return x
	case float64:
		return x
	case bool:
		return x
	case string:
		return x
	default:
		return fmt.Sprint(x)
	}
}

func exportTimings(messages []any, _ string) *pyval.Map {
	type stamped struct {
		msg *pyval.Map
		ts  float64
	}
	var timestamped []stamped
	roleCounts := pyval.NewMap()
	var toolCallsEmitted int64
	for _, raw := range messages {
		m := raw.(*pyval.Map)
		role, _ := m.Get("role")
		r := fmt.Sprint(role)
		if role == nil || r == "<nil>" || r == "" {
			r = "unknown"
		}
		if cur, ok := roleCounts.Get(r); ok {
			roleCounts.Set(r, cur.(int64)+1)
		} else {
			roleCounts.Set(r, int64(1))
		}
		if tc, ok := m.Get("tool_calls"); ok && tc != nil {
			if arr, ok := tc.([]any); ok {
				toolCallsEmitted += int64(len(arr))
			} else {
				toolCallsEmitted++
			}
		}
		if ts, ok := CoerceEpoch(m.M["timestamp"]); ok {
			timestamped = append(timestamped, stamped{m, ts})
		}
	}
	m := pyval.NewMap()
	m.Set("source", "message_timestamps")
	m.Set("available", len(timestamped) > 0)
	m.Set("complete", false)
	if len(timestamped) == 0 {
		m.Set("unavailable_reason", "no_timestamped_messages")
	} else {
		m.Set("unavailable_reason", nil)
	}
	mt := pyval.NewMap()
	mt.Set("available", int64(len(timestamped)))
	mt.Set("missing", int64(len(messages)-len(timestamped)))
	m.Set("message_timestamps", mt)
	if len(timestamped) == 0 {
		m.Set("first_message_at", nil)
		m.Set("last_message_at", nil)
		m.Set("wall_clock_ms", nil)
		m.Set("largest_gap_ms", nil)
	} else {
		first, last := timestamped[0].ts, timestamped[len(timestamped)-1].ts
		m.Set("first_message_at", isoUTC(first))
		m.Set("last_message_at", isoUTC(last))
		m.Set("wall_clock_ms", int64(math.Max(0, math.Round((last-first)*1000))))
	}
	var intervals []any
	var largest int64
	for i := 1; i < len(timestamped); i++ {
		prev, nxt := timestamped[i-1], timestamped[i]
		gap := int64(math.Max(0, math.Round((nxt.ts-prev.ts)*1000)))
		if gap > largest {
			largest = gap
		}
		iv := pyval.NewMap()
		iv.Set("from_message_id", sqlToPy(prev.msg.M["id"]))
		iv.Set("to_message_id", sqlToPy(nxt.msg.M["id"]))
		iv.Set("from_role", prev.msg.M["role"])
		iv.Set("to_role", nxt.msg.M["role"])
		iv.Set("gap_ms", gap)
		intervals = append(intervals, iv)
	}
	if len(timestamped) > 0 {
		if len(intervals) == 0 {
			m.Set("largest_gap_ms", nil)
		} else {
			m.Set("largest_gap_ms", largest)
		}
	}
	if intervals == nil {
		intervals = []any{}
	}
	m.Set("role_counts", roleCounts)
	var toolResults int64
	if v, ok := roleCounts.Get("tool"); ok {
		toolResults = v.(int64)
	}
	m.Set("tool_result_count", toolResults)
	m.Set("tool_calls_emitted", toolCallsEmitted)
	m.Set("intervals", intervals)
	return m
}

func isoUTC(ts float64) string {
	sec := int64(ts)
	nsec := int64(math.Round((ts - float64(sec)) * 1e9))
	return time.Unix(sec, nsec).UTC().Format("2006-01-02T15:04:05-07:00")
	// Python isoformat on UTC is +00:00, Go -07:00 with UTC is +00:00. Good.
}
