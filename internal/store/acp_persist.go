package store

import (
	"database/sql"
	"encoding/json"
	"strings"
)

// QueuedPromptMetadataKey is official QUEUED_PROMPT_METADATA_KEY.
const QueuedPromptMetadataKey = "_queued_prompt"

const resetEndReasonsSQL = "'session_reset', 'session_switch', 'idle', 'daily', 'suspended', 'resume_pending_expired'"

func jsonExtract(column, path string) string {
	return "json_extract(CASE WHEN json_valid(" + column + ") THEN " + column + " ELSE '{}' END, '" + path + "')"
}

// ReopenSession is official sessions.reopen: retire never-drained queued
// user rows, freeze markerless legacy reset children as _reset_from, clear
// ended_at/end_reason, then un-archive a lineage only the idle sweep archived.
func (db *DB) ReopenSession(id string) error {
	if id == "" {
		return nil
	}
	tx, err := db.SQL.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`UPDATE messages SET active = 0
		WHERE session_id = ? AND role = 'user' AND active = 1
		  AND COALESCE(`+jsonExtract("display_metadata", "$."+QueuedPromptMetadataKey)+`, 0) = 1`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE sessions AS child SET model_config = json_set(
			COALESCE(child.model_config, '{}'), '$._reset_from', child.parent_session_id)
		WHERE child.parent_session_id = ?
		  AND `+jsonExtract("child.model_config", "$._reset_from")+` IS NULL
		  AND `+jsonExtract("child.model_config", "$._branched_from")+` IS NULL
		  AND `+jsonExtract("child.model_config", "$._delegate_from")+` IS NULL
		  AND COALESCE(child.source, '') != 'tool'
		  AND child.started_at >= (SELECT p.started_at FROM sessions p WHERE p.id = child.parent_session_id)
		  AND EXISTS (
			SELECT 1 FROM sessions p
			 WHERE p.id = child.parent_session_id
			   AND p.end_reason IN (`+resetEndReasonsSQL+`)
			   AND child.session_key IS NOT NULL
			   AND child.session_key != ''
			   AND child.session_key = p.session_key
		  )`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE sessions SET ended_at = NULL, end_reason = NULL WHERE id = ?`, id); err != nil {
		return err
	}
	if err := unarchiveAutoArchivedLineage(tx, id); err != nil {
		return err
	}
	return tx.Commit()
}

const lineageCTESQL = `
WITH RECURSIVE
  ancestors(id) AS (
    SELECT ?
    UNION
    SELECT parent.id
    FROM ancestors a
    JOIN sessions child ON child.id = a.id
    JOIN sessions parent ON parent.id = child.parent_session_id
    WHERE parent.end_reason = 'compression'
      AND COALESCE(json_extract(CASE WHEN json_valid(child.model_config) THEN child.model_config ELSE '{}' END, '$._branched_from'), '') != parent.id
      AND COALESCE(json_extract(CASE WHEN json_valid(child.model_config) THEN child.model_config ELSE '{}' END, '$._delegate_from'), '') != parent.id
      AND COALESCE(json_extract(CASE WHEN json_valid(child.model_config) THEN child.model_config ELSE '{}' END, '$._reset_from'), '') != parent.id
      AND COALESCE(child.source, '') != 'tool'
  ),
  descendants(id) AS (
    SELECT ?
    UNION
    SELECT child.id
    FROM descendants d
    JOIN sessions parent ON parent.id = d.id
    JOIN sessions child ON child.parent_session_id = parent.id
    WHERE parent.end_reason = 'compression'
      AND COALESCE(json_extract(CASE WHEN json_valid(child.model_config) THEN child.model_config ELSE '{}' END, '$._branched_from'), '') != parent.id
      AND COALESCE(json_extract(CASE WHEN json_valid(child.model_config) THEN child.model_config ELSE '{}' END, '$._delegate_from'), '') != parent.id
      AND COALESCE(json_extract(CASE WHEN json_valid(child.model_config) THEN child.model_config ELSE '{}' END, '$._reset_from'), '') != parent.id
      AND COALESCE(child.source, '') != 'tool'
  ),
  lineage(id) AS (
    SELECT id FROM ancestors
    UNION
    SELECT id FROM descendants
  )`

func unarchiveAutoArchivedLineage(tx *sql.Tx, sessionID string) error {
	var one int
	err := tx.QueryRow(lineageCTESQL+`
		SELECT 1 FROM sessions
		 WHERE id IN (SELECT id FROM lineage) AND archived <> 0 AND COALESCE(auto_archived, 0) = 0
		 LIMIT 1`, sessionID, sessionID).Scan(&one)
	if err == nil {
		return nil // a manual archive in the lineage is left alone
	}
	if err != sql.ErrNoRows {
		return err
	}
	_, err = tx.Exec(lineageCTESQL+`
		UPDATE sessions SET archived = 0, auto_archived = 0
		 WHERE id IN (SELECT id FROM lineage) AND archived <> 0`, sessionID, sessionID)
	return err
}

// MergeSessionModelConfigCWD writes model_config.cwd, preserving other keys
// (official replace_session_config's cwd half, without an AIAgent).
func (db *DB) MergeSessionModelConfigCWD(id, cwd string) error {
	if id == "" || strings.TrimSpace(cwd) == "" {
		return nil
	}
	var raw sql.NullString
	if err := db.SQL.QueryRow(`SELECT model_config FROM sessions WHERE id = ?`, id).Scan(&raw); err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return err
	}
	meta := map[string]any{}
	if raw.Valid && strings.TrimSpace(raw.String) != "" {
		_ = json.Unmarshal([]byte(raw.String), &meta)
		if meta == nil {
			meta = map[string]any{}
		}
	}
	meta["cwd"] = cwd
	blob, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	_, err = db.SQL.Exec(`UPDATE sessions SET model_config = ? WHERE id = ?`, string(blob), id)
	return err
}

// UpdateSessionCWD is official update_session_cwd: write the cwd column and
// claim git_metadata_generation. Git fields are only overwritten when the
// cwd changes (cleared) or a non-empty probe value is supplied.
func (db *DB) UpdateSessionCWD(id, cwd, gitBranch, gitRepoRoot string, replaceGitMeta bool) (int, bool, error) {
	if id == "" || strings.TrimSpace(cwd) == "" {
		return 0, false, nil
	}
	var current sql.NullString
	if err := db.SQL.QueryRow(`SELECT cwd FROM sessions WHERE id = ?`, id).Scan(&current); err != nil {
		if err == sql.ErrNoRows {
			return 0, false, nil
		}
		return 0, false, err
	}
	branch := strings.TrimSpace(gitBranch)
	root := strings.TrimSpace(gitRepoRoot)
	sets := []string{"cwd = ?", "git_metadata_generation = COALESCE(git_metadata_generation, 0) + 1"}
	params := []any{cwd}
	if current.String != cwd || replaceGitMeta {
		sets = append(sets, "git_branch = ?", "git_repo_root = ?")
		params = append(params, nullStr(branch), nullStr(root))
	} else {
		if branch != "" {
			sets = append(sets, "git_branch = ?")
			params = append(params, branch)
		}
		if root != "" {
			sets = append(sets, "git_repo_root = ?")
			params = append(params, root)
		}
	}
	params = append(params, id)
	if _, err := db.SQL.Exec(`UPDATE sessions SET `+strings.Join(sets, ", ")+` WHERE id = ?`, params...); err != nil {
		return 0, false, err
	}
	var gen int
	if err := db.SQL.QueryRow(`SELECT git_metadata_generation FROM sessions WHERE id = ?`, id).Scan(&gen); err != nil {
		return 0, false, err
	}
	return gen, true, nil
}

// PublishGitMetadata is official publish_session_git_metadata: write branch
// and/or root only while the cwd claim's generation is still current.
func (db *DB) PublishGitMetadata(id, cwd string, generation int, gitBranch, gitRepoRoot string) (bool, error) {
	if id == "" || strings.TrimSpace(cwd) == "" || generation < 1 {
		return false, nil
	}
	branch := strings.TrimSpace(gitBranch)
	root := strings.TrimSpace(gitRepoRoot)
	if branch == "" && root == "" {
		return false, nil
	}
	sets := []string{}
	params := []any{}
	if branch != "" {
		sets = append(sets, "git_branch = ?")
		params = append(params, branch)
	}
	if root != "" {
		sets = append(sets, "git_repo_root = ?")
		params = append(params, root)
	}
	params = append(params, id, cwd, generation)
	res, err := db.SQL.Exec(
		`UPDATE sessions SET `+strings.Join(sets, ", ")+
			` WHERE id = ? AND cwd = ? AND git_metadata_generation = ?`, params...)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// ListDisplayMessages is official TranscriptView.DISPLAY for ACP replay:
// active or compacted rows plus removed-row identities for drop_removed,
// skipping model_only on the visible set, then official display-generation
// dedup (later tool copies of an archived original, one representative per
// logical message, live preferred then newest, ordered by first-row id).
func (db *DB) ListDisplayMessages(sessionID string) ([]Message, error) {
	if err := db.EnsureDisplayOrder(sessionID); err != nil {
		return nil, err
	}
	rows, err := db.SQL.Query(`
SELECT id, session_id, role, content, timestamp, tool_call_id, tool_name, tool_calls,
       COALESCE(display_kind, ''), COALESCE(display_metadata, ''),
       COALESCE(reasoning, ''), COALESCE(reasoning_content, ''),
       COALESCE(_compressed_summary, 0), COALESCE(active, 1), COALESCE(compacted, 0),
       COALESCE(message_uid, ''), COALESCE(absorbed_message_uids, ''), display_order, display_identity
FROM messages
WHERE session_id = ?
  AND (
    ((COALESCE(active, 1) = 1 OR COALESCE(compacted, 0) = 1)
      AND COALESCE(json_extract(CASE WHEN json_valid(display_metadata) THEN display_metadata ELSE '{}' END, '$.model_only'), 0) = 0)
    OR (COALESCE(active, 1) = 0 AND COALESCE(compacted, 0) = 0)
  )
ORDER BY id`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []Message
	for rows.Next() {
		var m Message
		var content, tcid, tname, tcalls, dkind, dmeta, reason, rcontent *string
		var compressed, active, compacted int
		var order sql.NullInt64
		var ident []byte
		if err := rows.Scan(&m.ID, &m.SessionID, &m.Role, &content, &m.Timestamp, &tcid, &tname, &tcalls,
			&dkind, &dmeta, &reason, &rcontent, &compressed, &active, &compacted,
			&m.MessageUID, &m.AbsorbedUIDs, &order, &ident); err != nil {
			return nil, err
		}
		m.Content = deref(content)
		m.ToolCallID = deref(tcid)
		m.ToolName = deref(tname)
		m.ToolCalls = deref(tcalls)
		m.DisplayKind = deref(dkind)
		m.DisplayMetadata = deref(dmeta)
		m.Reasoning = deref(reason)
		m.ReasoningContent = deref(rcontent)
		m.CompressedSummary = compressed != 0
		m.Active = active != 0
		m.Compacted = compacted != 0
		if order.Valid {
			m.DisplayOrder = order.Int64
			m.HasDisplayOrder = true
		}
		m.DisplayIdentity = ident
		all = append(all, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return dedupeDisplayGenerations(all), nil
}
