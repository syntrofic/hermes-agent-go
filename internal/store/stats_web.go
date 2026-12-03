package store

import (
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// GetDashboardSessionStats is official GET /api/sessions/stats typography:
// counts pair with the listing (exclude_children=True, so compression
// continuations and sub-agent runs are omitted; branch/reset children stay).
// Hidden rows are included (official _session_filter_where has no hidden
// clause). Local reset-lineage exclude_superseded_segments is leftover.
func (db *DB) GetDashboardSessionStats() (*pyval.Map, error) {
	total, err := db.countDashboardSessions(true, false)
	if err != nil {
		return nil, err
	}
	active, err := db.countDashboardSessions(false, false)
	if err != nil {
		return nil, err
	}
	archived, err := db.countDashboardSessions(false, true)
	if err != nil {
		return nil, err
	}
	var messages int64
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM messages`).Scan(&messages); err != nil {
		return nil, err
	}
	bySource, err := db.countDashboardSessionsBySource()
	if err != nil {
		bySource = pyval.NewMap()
	}
	out := pyval.NewMap()
	out.Set("total", total)
	out.Set("active_store", active)
	out.Set("archived", archived)
	out.Set("messages", messages)
	out.Set("by_source", bySource)
	return out, nil
}

func dashboardCountWhere(includeArchived, archivedOnly bool) []string {
	where := []string{
		"(s.parent_session_id IS NULL OR " + listableChildSQL + ")",
		`json_extract((CASE WHEN json_valid(s.model_config) THEN s.model_config ELSE json_object() END), '$._delegate_from') IS NULL`,
	}
	if archivedOnly {
		where = append(where, "s.archived = 1")
	} else if !includeArchived {
		where = append(where, "s.archived = 0")
	}
	return where
}

func (db *DB) countDashboardSessions(includeArchived, archivedOnly bool) (int64, error) {
	where := dashboardCountWhere(includeArchived, archivedOnly)
	var n int64
	err := db.SQL.QueryRow(`SELECT COUNT(*) FROM sessions s WHERE ` + strings.Join(where, " AND ")).Scan(&n)
	return n, err
}

func (db *DB) countDashboardSessionsBySource() (*pyval.Map, error) {
	where := dashboardCountWhere(true, false)
	rows, err := db.SQL.Query(`
		SELECT COALESCE(NULLIF(s.source, ''), 'cli') AS source, COUNT(*) AS count
		FROM sessions s WHERE ` + strings.Join(where, " AND ") + `
		GROUP BY COALESCE(NULLIF(s.source, ''), 'cli')
		ORDER BY count DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := pyval.NewMap()
	for rows.Next() {
		var src string
		var n int64
		if err := rows.Scan(&src, &n); err != nil {
			return nil, err
		}
		out.Set(src, n)
	}
	return out, rows.Err()
}
