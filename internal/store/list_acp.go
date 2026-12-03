package store

import (
	"database/sql"
	"encoding/json"
	"strings"
)

// ACPCatalogRow is one official ACP catalog entry (read_catalog_rows / as_list_row subset).
type ACPCatalogRow struct {
	ID            string
	Source        string
	CreatedSource string
	Title         string
	Preview       string
	LastActive    float64
	StartedAt     float64
	CWD           string
	ModelConfig   string
	MessageCount  int
	HasLastActive bool
	HasStarted    bool
}

// SessionCWD is official catalog cwd: the cwd column, else model_config.cwd, else ".".
func (r ACPCatalogRow) SessionCWD() string {
	if s := strings.TrimSpace(r.CWD); s != "" {
		return s
	}
	var meta map[string]any
	if r.ModelConfig != "" && json.Unmarshal([]byte(r.ModelConfig), &meta) == nil {
		if cwd, ok := meta["cwd"].(string); ok && strings.TrimSpace(cwd) != "" {
			return cwd
		}
	}
	return "."
}

// ListACPCatalog is the official ACP historical catalog query: source acp or
// local+created_source=acp, not archived/hidden, message_count >= 1, official
// child visibility, cap 1000, last_active descending. Does not write.
func (db *DB) ListACPCatalog() ([]ACPCatalogRow, error) {
	lastActive := `COALESCE(
		(SELECT MAX(_v.v) FROM (
			SELECT s.last_activity_at AS v
			UNION ALL
			SELECT MAX(m.timestamp) FROM messages m
			 WHERE m.session_id = s.id AND m.timestamp BETWEEN 0 AND 4200000000.0
		) _v WHERE _v.v BETWEEN 0 AND 4200000000.0),
		CASE WHEN s.started_at BETWEEN 0 AND 4200000000.0 THEN s.started_at END
	)`
	previewRaw := `COALESCE((SELECT SUBSTR(LTRIM(m.content), 1, 2000) FROM messages m
		WHERE m.session_id = s.id AND m.role = 'user' AND m.content IS NOT NULL
		  AND COALESCE(m.display_kind, '') <> 'hidden'
		ORDER BY m.timestamp, m.id LIMIT 1), '')`
	q := `SELECT s.id, s.source, COALESCE(s.created_source, ''), COALESCE(s.title, ''),
		` + previewRaw + ` AS _preview_raw,
		` + lastActive + ` AS last_active,
		s.started_at, COALESCE(s.cwd, ''), COALESCE(s.model_config, ''),
		COALESCE(s.message_count, 0)
		FROM sessions s
		WHERE s.archived = 0
		  AND s.hidden = 0
		  AND (s.parent_session_id IS NULL OR ` + listableChildSQL + `)
		  AND json_extract((CASE WHEN json_valid(s.model_config) THEN s.model_config ELSE json_object() END), '$._delegate_from') IS NULL
		  AND (s.source = ? OR (s.source = 'local' AND s.created_source = ?))
		  AND s.message_count >= 1
		ORDER BY last_active DESC, s.started_at DESC, s.id DESC
		LIMIT 1000`
	rows, err := db.SQL.Query(q, "acp", "acp")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ACPCatalogRow
	for rows.Next() {
		var r ACPCatalogRow
		var last, started sql.NullFloat64
		var raw string
		if err := rows.Scan(&r.ID, &r.Source, &r.CreatedSource, &r.Title, &raw,
			&last, &started, &r.CWD, &r.ModelConfig, &r.MessageCount); err != nil {
			return nil, err
		}
		if last.Valid {
			r.LastActive = last.Float64
			r.HasLastActive = true
		}
		if started.Valid {
			r.StartedAt = started.Float64
			r.HasStarted = true
		}
		r.Preview = shapePreview(raw)
		out = append(out, r)
	}
	return out, rows.Err()
}
