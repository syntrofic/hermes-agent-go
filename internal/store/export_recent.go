package store

import (
	"database/sql"
	"strings"
)

// MostRecentTraceSession is sessions.list_sessions(SessionQuery(order=LAST_ACTIVE),
// SessionWindow(limit=1)). Rank each listed root by activity across all its
// compression continuations, then project only the winning root to its tip.
// An empty session is a legitimate result; do not silently export an older one.
func (db *DB) MostRecentTraceSession() (string, error) {
	rows, err := db.BrowseSessions(ListOpts{Limit: 1, All: true})
	if err != nil || len(rows) == 0 {
		return "", err
	}
	return rows[0].ID, nil
}

// BrowseSessions ranks roots before LIMIT, then projects the selected
// compression chains to their live tips. This is the same selection as
// sessions.list_sessions(..., order=LAST_ACTIVE) used by trace export.
func (db *DB) BrowseSessions(opts ListOpts) ([]ListEntry, error) {
	filter := ""
	var args []any
	switch opts.Source {
	case "":
		if !opts.All {
			filter = " AND s.message_count >= 1 AND s.source NOT IN (" + placeholders(len(AutomatedSources)) + ")"
			args = toAny(AutomatedSources)
		}
	case "cli", "tui", "acp":
		filter = " AND (s.source=? OR (s.source='local' AND s.created_source=?))"
		args = []any{opts.Source, opts.Source}
	case "gui", "desktop":
		filter = " AND (s.source IN ('gui','desktop') OR (s.source='local' AND s.created_source IN ('gui','desktop')))"
	default:
		filter = " AND s.source=?"
		args = []any{opts.Source}
	}
	args = append(args, opts.Limit)
	tx, err := db.beginRead()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	roots, err := recentRoots(tx, filter, args)
	if err != nil {
		return nil, err
	}
	// Keep preview and message text lookups off the unbounded roots scan.
	const preview = `COALESCE((SELECT SUBSTR(LTRIM(m.content),1,2000) FROM messages m INDEXED BY idx_messages_session
		WHERE m.session_id=s.id AND m.role='user' AND m.content IS NOT NULL AND COALESCE(m.display_kind,'')!='hidden'
		ORDER BY m.timestamp,m.id LIMIT 1),'')`
	stmt, err := tx.Prepare(`SELECT title,` + preview + `,` + lastActiveSQL + `,COALESCE(message_count,0) FROM sessions s WHERE id=?`)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()
	var entries []ListEntry
	for _, root := range roots {
		entry := ListEntry{ID: root.id, Source: root.source}
		if root.compressed {
			entry.ID, entry.Title, err = resumeTip(tx, root.id)
			if err != nil {
				return nil, err
			}
		}
		var title sql.NullString
		var active any
		if err := stmt.QueryRow(entry.ID).Scan(&title, &entry.Preview, &active, &entry.MessageCount); err != nil {
			return nil, err
		}
		if title.Valid {
			entry.Title = title.String
		}
		entry.LastActive, _ = CoerceEpoch(active)
		entry.Preview = shapePreview(entry.Preview)
		entries = append(entries, entry)
	}
	return entries, nil
}

type listedRoot struct {
	id, source string
	compressed bool
}

// recentRoots ranks compression chains before applying the caller's page limit.
func recentRoots(tx *sql.Tx, filter string, args []any) ([]listedRoot, error) {
	continuation := `parent.end_reason = 'compression'
		AND ` + jsonExtract("child.model_config", "$._branched_from") + ` IS NULL
		AND ` + jsonExtract("child.model_config", "$._delegate_from") + ` IS NULL
		AND ` + jsonExtract("child.model_config", "$._reset_from") + ` IS NULL
		AND COALESCE(child.source,'') != 'tool'`
	// Canonical local resets keep one listing row. Earlier reset roots
	// in the owner's policy receipt are superseded before the page is cut.
	query := `WITH RECURSIVE
	policies AS (
		SELECT key,value FROM state_meta AS meta
		WHERE key GLOB 'gateway.local_policy.v1:*' AND json_valid(value)
		AND json_type(value,'$.session_id')='text'
		AND json_array_length(value,'$.lineage')>1
		AND NOT EXISTS(SELECT 1 FROM json_each(meta.value,'$.lineage') WHERE type!='text')
	),
	starts AS (
		SELECT p.key, el.value AS id, el.key AS pos
		FROM policies p, json_each(p.value,'$.lineage') el
		LEFT JOIN sessions prev ON prev.id=json_extract(p.value,'$.lineage['||max(0,el.key-1)||']')
		WHERE el.key=0 OR prev.end_reason='session_reset'
	),
	roots AS (
		SELECT s.id FROM sessions s
		WHERE s.archived=0 AND s.hidden=0 ` + filter + `
		AND ` + jsonExtract("s.model_config", "$._delegate_from") + ` IS NULL
		AND (s.parent_session_id IS NULL OR ` + listableChildSQL + `
			OR EXISTS (SELECT 1 FROM sessions p WHERE p.id=s.parent_session_id
				AND p.end_reason IN (` + resetEndReasonsSQL + `) AND s.session_key!='' AND p.session_key=s.session_key))
		AND s.id NOT IN (SELECT a.id FROM starts a JOIN starts b ON b.key=a.key AND b.pos>a.pos)
	),
	chain(root,current) AS (
		SELECT id,id FROM roots WHERE EXISTS (SELECT 1 FROM sessions c WHERE c.parent_session_id=roots.id)
		UNION
		SELECT c.root,child.id FROM chain c
		JOIN sessions parent ON parent.id=c.current
		JOIN sessions child ON child.parent_session_id=c.current
		WHERE ` + continuation + `
	),
	activity AS (
		SELECT root,MAX(` + lastActiveSQL + `) AS last_activity FROM chain JOIN sessions s ON s.id=current GROUP BY root
	)
	SELECT s.id, s.source, COALESCE(s.end_reason,'')='compression' FROM roots r JOIN sessions s ON s.id=r.id LEFT JOIN activity a ON a.root=r.id
	ORDER BY COALESCE(a.last_activity,` + lastActiveSQL + `) DESC,s.started_at DESC,s.id DESC LIMIT ?`
	rows, err := tx.Query(query, args...)
	if err != nil {
		return nil, err
	}
	var roots []listedRoot
	for rows.Next() {
		var row listedRoot
		if err := rows.Scan(&row.id, &row.source, &row.compressed); err != nil {
			rows.Close()
			return nil, err
		}
		roots = append(roots, row)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return roots, nil
}

// resumeTip projects the latest continuation, inheriting the nearest title.
func resumeTip(tx *sql.Tx, id string) (string, string, error) {
	chain, title, err := resumeChain(tx, id)
	if err != nil {
		return "", "", err
	}
	return chain[len(chain)-1], title, nil
}

func resumeChain(tx *sql.Tx, id string) ([]string, string, error) {
	chain := []string{id}
	continuation := "parent.end_reason='compression' " + nonContinuationChildSQL("child.", "parent.id")
	// A chat's worker cannot become its next segment. Worker-to-worker
	// continuations and explicitly adopted chat rows are still valid.
	next := `SELECT child.id,COALESCE(parent.title,'') FROM sessions parent JOIN sessions child ON child.parent_session_id=parent.id
		WHERE parent.id=? AND ` + continuation + `
		AND (COALESCE(child.created_source,'')!='subagent' OR ` + jsonExtract("child.model_config", "$._chat_adopted") + ` IS NOT NULL
			OR ((parent.created_source='subagent' OR parent.source='subagent'
				OR COALESCE(` + jsonExtract("parent.model_config", "$._delegate_from") + `,'')!='')
				AND ` + jsonExtract("parent.model_config", "$._chat_adopted") + ` IS NULL))
		ORDER BY CASE WHEN child.end_reason='compression' THEN 0 WHEN child.ended_at IS NULL THEN 1 ELSE 2 END,
			` + strings.ReplaceAll(lastActiveSQL, "s.", "child.") + ` DESC,child.started_at DESC,child.id DESC LIMIT 1`
	seen := map[string]bool{id: true}
	var title string
	for range 1000 {
		var child, parentTitle string
		err := tx.QueryRow(next, id).Scan(&child, &parentTitle)
		if err == sql.ErrNoRows {
			break
		}
		if err != nil {
			return nil, "", err
		}
		if child == "" || seen[child] {
			break
		}
		seen[child] = true
		if parentTitle != "" {
			title = parentTitle
		}
		chain = append(chain, child)
		id = child
	}
	return chain, title, nil
}
